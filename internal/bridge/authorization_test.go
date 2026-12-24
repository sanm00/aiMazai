package bridge

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"
)

func TestSessionLifetimeAndRenewal(t *testing.T) {
	ctx := context.Background()
	prompts := 0
	h := New(Demo{io.Discard}, "owner", false, func(context.Context, string, string) *Result {
		prompts++
		if prompts == 2 {
			return Error("ASK_DENIED")
		}
		return nil
	})
	r := Request{Agent: "codex", Session: "sensitive-session", Op: "authorize"}
	first := h.Do(ctx, r)
	if first.Lifetime == nil || first.ExpiresAt.Sub(first.AuthorizedAt) != 24*time.Hour || first.RemainingSeconds != 86400 {
		t.Fatal(first)
	}
	second := h.Do(ctx, r)
	if prompts != 1 || second.ExpiresAt != first.ExpiresAt || second.Ref != first.Ref {
		t.Fatal("sliding grant", second)
	}
	r.Renew = true
	if got := h.Do(ctx, r); got.Code != "ASK_DENIED" {
		t.Fatal(got)
	}
	st := h.Do(ctx, Request{Op: "status", Agent: r.Agent, Session: r.Session})
	if !*st.Authorized || st.ExpiresAt != first.ExpiresAt || st.Ref != first.Ref {
		t.Fatal(st)
	}
	askReq := Request{Op: "ask", Text: "result", Agent: r.Agent, Session: r.Session, Timeout: 24 * time.Hour}
	q := h.Do(ctx, askReq)
	h.AuthorizationTTL = 48 * time.Hour
	renewed := h.Do(ctx, r)
	if prompts != 3 || !renewed.ExpiresAt.After(first.ExpiresAt) {
		t.Fatal(renewed)
	}
	h.Prune(first.ExpiresAt)
	wait := Request{Op: "wait", ID: q.ID, Agent: r.Agent, Session: r.Session}
	if got := h.Do(ctx, wait); got.Code != "AUTH_EXPIRED" {
		t.Fatal("renewal extended an existing wait", got)
	}
	grant := authorize(t, h, "cursor", "")
	list := h.Do(ctx, Request{Op: "sessions"})
	if len(list.Sessions) != 2 || list.Sessions[0].Ref != renewed.Ref || list.Sessions[1].Kind != "conversation" {
		t.Fatal(list)
	}
	data, err := json.Marshal(list)
	if err != nil || strings.Contains(string(data), r.Session) || strings.Contains(string(data), grant) || strings.Contains(string(data), q.ID) {
		t.Fatalf("list leaked private fields: %s", data)
	}
	h.Prune(renewed.ExpiresAt.Add(time.Minute))
	if len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 0 {
		t.Fatal("stale rows")
	}
	if res := h.Do(ctx, askReq); res.Status != "sent" || !res.NotificationOnly || prompts != 4 {
		t.Fatal("expiry triggered a dialog", res)
	}
}

func TestAuthorizationStopsWait(t *testing.T) {
	for _, session := range []string{"private", "default"} {
		t.Run(session, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			h := New(Demo{io.Discard}, "owner", false, accepted)
			h.AuthorizationTTL = 150 * time.Millisecond
			grant := authorize(t, h, "test", session)
			q := h.Do(ctx, Request{Op: "ask", Agent: "test", Session: session, Grant: grant, Text: "hi", Timeout: time.Hour})
			if q.Status != "waiting" {
				t.Fatal(q)
			}
			w := Request{Op: "wait", ID: q.ID, Agent: "test", Session: session, Grant: grant, Wait: time.Hour}
			if got := h.Do(ctx, w); got.Code != "AUTH_EXPIRED" || got.Content != "" {
				t.Fatal(got)
			}
			h.Receive(Event{"event", "local", q.ID, "owner", "late"})
			if got := h.Do(ctx, w); got.Code != "AUTH_EXPIRED" || got.Content != "" {
				t.Fatal(got)
			}
			if len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 0 {
				t.Fatal("stale grant")
			}
		})
	}
}

func TestExpireBufferedReply(t *testing.T) {
	ctx := context.Background()
	h := New(Demo{io.Discard}, "owner", false, accepted)
	h.AuthorizationTTL = time.Minute
	id := ask(t, h, "a")
	h.Receive(Event{"event", "local", id, "owner", "private"})
	h.Prune(time.Now().Add(time.Minute))
	if got := h.Do(ctx, Request{Op: "wait", ID: id, Session: "a"}); got.Code != "AUTH_EXPIRED" || got.Content != "" {
		t.Fatal(got)
	}
	if h.requests[id].reply != "" {
		t.Fatal("buffer not cleared")
	}
}

func TestExpiryDuringVerification(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ch := gatedReply{Demo{io.Discard}, make(chan struct{}), make(chan struct{})}
	h := New(ch, "owner", false, accepted)
	h.AuthorizationTTL = 200 * time.Millisecond
	id := ask(t, h, "a")
	h.Receive(Event{"event", "local", id, "owner", "secret"})
	if r := h.Do(ctx, Request{Op: "wait", ID: id, Session: "a"}); r.Code != "AUTH_EXPIRED" || r.Content != "" {
		t.Fatal(r)
	}
}

func TestRevokeAllCancelsGrantsWaitersAndPrompts(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	entered := make(chan struct{})
	h := New(Demo{io.Discard}, "owner", false, func(ctx context.Context, label, project string) *Result {
		if project == "pending" {
			close(entered)
			<-ctx.Done()
		}
		return nil
	})
	id := ask(t, h, "a")
	grant := authorize(t, h, "cursor", "")
	once := h.Do(ctx, Request{Op: "ask", Agent: "cursor", Grant: grant, Text: "result", Timeout: time.Hour})
	authorize(t, h, "other", "")
	result := make(chan *Result, 1)
	go func() { result <- h.Do(ctx, Request{Op: "authorize", Project: "pending"}) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if r := h.Do(ctx, Request{Op: "revoke", All: true}); r.Status != "revoked" {
		t.Fatal(r)
	}
	if r := <-result; r.Status != "cancelled" || len(h.grants) > 0 || h.requests[id].active() || h.requests[once.ID].active() {
		t.Fatal(r)
	}
}

func TestTimeoutBeforeApprovalExpires(t *testing.T) {
	h := New(Demo{io.Discard}, "owner", false, accepted)
	authorize(t, h, "codex", "one")
	q := h.Do(context.Background(), Request{Op: "ask", Agent: "codex", Session: "one", Text: "done", Timeout: time.Minute})
	h.Prune(time.Now().Add(time.Minute))
	if got := h.Do(context.Background(), Request{Op: "wait", Agent: "codex", Session: "one", ID: q.ID}); got.Status != "expired" || got.Code != "" {
		t.Fatal(got)
	}
	if st := h.Do(context.Background(), Request{Op: "status", Agent: "codex", Session: "one"}); !*st.Authorized {
		t.Fatal(st)
	}
}

func TestSessionExpiryWithoutPrune(t *testing.T) {
	h := New(Demo{io.Discard}, "owner", false, accepted)
	h.AuthorizationTTL = time.Nanosecond
	ctx := context.Background()
	s := Request{Op: "authorize", Agent: "codex", Session: "one"}
	first := h.Do(ctx, s)
	time.Sleep(time.Millisecond)
	if r := h.Do(ctx, Request{Op: "status", Agent: s.Agent, Session: s.Session}); *r.Authorized || r.Lifetime != nil {
		t.Fatal(r)
	}
	if next := h.Do(ctx, s); next.Ref == first.Ref || next.Status != "authorized" {
		t.Fatal(next)
	}
}

func TestRevokeByRef(t *testing.T) {
	ctx := context.Background()
	h := New(Demo{io.Discard}, "owner", false, accepted)
	for _, name := range []string{"one", "two"} {
		authorize(t, h, "codex", name)
		r := h.Do(ctx, Request{Op: "ask", Agent: "codex", Session: name, Timeout: time.Hour, Text: "continue?"})
		if r.Status != "waiting" {
			t.Fatal(r)
		}
	}
	st := h.Do(ctx, Request{Op: "status", Agent: "codex", Session: "one"})
	if st.Waiting != 2 || st.AuthorizedSessions != 2 {
		t.Fatal(st)
	}
	revoke := func(ref string) *Result { return h.Do(ctx, Request{Op: "revoke", Ref: ref}) }
	if revoke(st.Ref[:5]).Code != "INVALID_REF" || revoke("missing").Code != "UNKNOWN_REF" {
		t.Fatal("invalid ref accepted")
	}
	other := h.grants["codex/two"]
	other.ref = st.Ref[:6] + "abcdef"
	if st.Ref == other.ref {
		other.ref = st.Ref[:6] + "012345"
	}
	h.grants["codex/two"] = other
	if revoke(st.Ref[:6]).Code != "AMBIGUOUS_REF" {
		t.Fatal("ambiguous ref accepted")
	}
	if got := revoke(st.Ref); got.Status != "revoked" {
		t.Fatal(got)
	}
	rows := h.Do(ctx, Request{Op: "sessions"}).Sessions
	if len(rows) != 1 || rows[0].Ref != other.ref || rows[0].Waiting != 1 {
		t.Fatal(rows)
	}
	if st := h.Do(ctx, Request{Op: "status"}); st.Waiting != 1 || st.AuthorizedSessions != 1 {
		t.Fatal(st)
	}
}

func TestOwnerConversation(t *testing.T) {
	for _, session := range []string{"default", "stable"} {
		t.Run(session, func(t *testing.T) {
			ctx := context.Background()
			prompts := 0
			h := New(Demo{io.Discard}, "owner", false, func(context.Context, string, string) *Result { prompts++; return nil })
			r := Request{Op: "authorize", Agent: "terminal", Session: session}
			auth := h.Do(ctx, r)
			if auth.Status != "authorized" || (auth.Grant != "") != (session == "default") {
				t.Fatal(auth)
			}
			r.Grant = auth.Grant
			var previous string
			for i, content := range []string{"修复问题", "结束测试后发结果", "结束"} {
				q := r
				q.Op, q.Text, q.Timeout = "ask", "review", time.Hour
				res := h.Do(ctx, q)
				if res.Status != "waiting" || res.ID == previous || res.Grant != "" {
					t.Fatal(res)
				}
				rows := h.Do(ctx, Request{Op: "sessions"}).Sessions
				if len(rows) != 1 || rows[0].Waiting != 1 || rows[0].Ref != auth.Ref || !rows[0].ExpiresAt.Equal(auth.ExpiresAt) {
					t.Fatal(rows)
				}
				w := r
				w.Op, w.ID = "wait", res.ID
				if previous != "" {
					h.Receive(Event{"late", "local", previous, "owner", "old"})
					h.Receive(Event{"first", "local", res.ID, "owner", "duplicate"})
				}
				h.Receive(Event{NewID(), "local", res.ID, "other", "结束"})
				if got := h.Do(ctx, w); got.Status != "waiting" {
					t.Fatal(got)
				}
				event := NewID()
				if i == 0 {
					event = "first"
				}
				h.Receive(Event{event, "local", res.ID, "owner", content})
				reply := h.Do(ctx, w)
				if reply.Status != "replied" || reply.Content != content || reply.Ended != (i == 2) || reply.Grant != "" {
					t.Fatal(reply)
				}
				if replay := h.Do(ctx, w); replay.Status != "consumed" || replay.Content != "" {
					t.Fatal(replay)
				}
				previous = res.ID
			}
			if prompts != 1 {
				t.Fatal(prompts)
			}
			r.Op = "status"
			if status := h.Do(ctx, r); *status.Authorized != (session == "stable") {
				t.Fatal(status)
			}
		})
	}
}

func TestConversationIsolationAndCleanup(t *testing.T) {
	ctx := context.Background()
	for _, end := range []string{"cancel", "revoke", "ref", "disconnect", "timeout", "between", "wake"} {
		t.Run(end, func(t *testing.T) {
			h := New(Demo{io.Discard}, "owner", false, accepted)
			auth := h.Do(ctx, Request{Op: "authorize", Agent: "agent"})
			a := Request{Agent: "agent", Grant: auth.Grant, Op: "ask", Text: "one", Timeout: time.Minute}
			b := a
			b.Grant = authorize(t, h, b.Agent, "")
			first, second := h.Do(ctx, a), h.Do(ctx, b)
			if first.Status != "waiting" || second.Status != "waiting" || a.Grant == b.Grant {
				t.Fatal(first, second)
			}
			h.Receive(Event{"evt", "local", first.ID, "owner", "ok"})
			for _, op := range []string{"request_status", "cancel", "wait"} {
				for _, grant := range []string{"", b.Grant} {
					if got := h.Do(ctx, Request{Op: op, Agent: a.Agent, ID: first.ID, Grant: grant}); got.Code != "UNKNOWN_REQUEST" || got.Content != "" {
						t.Fatal(got)
					}
				}
			}
			switch end {
			case "cancel":
				h.Do(ctx, Request{Op: "cancel", ID: first.ID, Agent: a.Agent, Grant: a.Grant})
			case "revoke":
				h.Do(ctx, Request{Op: "revoke", Agent: a.Agent, Grant: a.Grant})
			case "ref":
				h.Do(ctx, Request{Op: "revoke", Ref: auth.Ref})
			case "disconnect", "timeout":
				h.mu.Lock()
				p := h.requests[first.ID]
				when := p.reconnectBy
				if end == "timeout" {
					when = p.until
				}
				p.expire(when)
				h.mu.Unlock()
			case "wake":
				h.mu.Lock()
				h.requests[first.ID].reconnectBy = time.Now().Add(-time.Minute)
				h.mu.Unlock()
				status := h.Do(ctx, Request{Op: "status", Agent: a.Agent, Grant: a.Grant})
				if *status.Authorized || status.AuthorizedSessions != 1 || status.Waiting != 1 {
					t.Fatal(status)
				}
			case "between":
				w := Request{Agent: a.Agent, Grant: a.Grant, Op: "wait", ID: first.ID}
				if got := h.Do(ctx, w); got.Content != "ok" {
					t.Fatal(got)
				}
				if got := h.Do(ctx, Request{Op: "cancel", Grant: a.Grant, Agent: a.Agent}); got.Status != "cancelled" {
					t.Fatal(got)
				}
			}
			if got := h.Do(ctx, a); got.Code != "UNKNOWN_GRANT" {
				t.Fatal(got)
			}
			if got := h.Do(ctx, Request{Op: "wait", ID: first.ID, Agent: a.Agent, Grant: a.Grant}); got.Content != "" {
				t.Fatal(got)
			}
			h.Receive(Event{"other", "local", second.ID, "owner", "keep"})
			if got := h.Do(ctx, Request{Op: "wait", ID: second.ID, Agent: b.Agent, Grant: b.Grant}); got.Content != "keep" {
				t.Fatal(got)
			}
		})
	}
}
