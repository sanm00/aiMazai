package bridge

import (
	"context"
	"testing"
	"time"

	"mazai/internal/agent"
)

func (s *fakeSession) localTurn(turn, project string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.snap = agent.Snapshot{Turn: turn, Project: project, Status: "inProgress", Inputs: []agent.Input{{Text: "local task"}}}
}

func TestSessionGrantReuse(t *testing.T) {
	ctx := context.Background()
	s := fixture()
	h, out := hub(t, fakeAgent{"one": s})
	prompts := 0
	h.approve = func(context.Context, string, string) *Result { prompts++; return nil }
	first := h.Do(ctx, connect("one"))
	if first.Status != "connected" || first.Reused || first.ExpiresAt.Sub(first.AuthorizedAt) != 24*time.Hour {
		t.Fatal(first)
	}
	s.finish("", "first")
	old := notified(t, h, out, "first")
	s.localTurn("private", "review")
	status := func() *Result { return h.Do(ctx, Request{Op: "status", Session: "one"}) }
	waitFor(t, func() bool { return !*status().Authorized })
	if paused := status(); !paused.SessionAuthorized || paused.Ref != first.Ref || paused.IdleExpiresAt != nil || paused.ExpiresAt != first.ExpiresAt {
		t.Fatal(paused)
	}
	h.Receive(old)
	s.finish("", "private result")
	if got := h.Do(ctx, connect("one")); got.Code != "ACTIVE_TURN_REQUIRED" {
		t.Fatal(got)
	}
	s.localTurn("requested", "review")
	again := h.Do(ctx, connect("one"))
	if again.Status != "connected" || !again.Reused || again.Ref != first.Ref || again.ExpiresAt != first.ExpiresAt || again.AuthorizedAt != first.AuthorizedAt || prompts != 1 {
		t.Fatal(again, prompts)
	}
	s.finish("", "second")
	latest := notified(t, h, out, "second")
	old.ID = NewID()
	old.Text = "stale"
	h.Receive(old)
	h.Receive(latest)
	msg := recv(t, s.submitted)
	if msg.text != latest.Text || len(s.submitted) != 0 {
		t.Fatal("stale reply submitted", msg)
	}
	s.finish(msg.key, "remote answer")
	stop := notified(t, h, out, "remote answer")
	stop.Text = "/stop"
	h.Receive(stop)
	if status().SessionAuthorized || len(out) != 0 {
		t.Fatal("stop did not revoke grant")
	}
	s.localTurn("third", "review")
	if r := h.Do(ctx, selfSend("explicit")); r.Status != "sent" || r.Reused || prompts != 2 {
		t.Fatal(r, prompts)
	}
}

func TestGrantScopeAndRevocation(t *testing.T) {
	for _, mode := range []string{"idle", "ref", "session", "all", "expiry", "project", "instance", "thread", "agent"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s := fixture()
			a := fakeAgent{"one": s, "two": fixture()}
			h, out := hub(t, a)
			h.Agents["other"] = a
			prompts := 0
			h.approve = func(context.Context, string, string) *Result { prompts++; return nil }
			if mode == "idle" {
				h.IdleTimeout = 40 * time.Millisecond
			}
			first := h.Do(ctx, connect("one"))
			s.finish("", "done")
			old := notified(t, h, out, "done")
			if mode != "idle" {
				s.localTurn("new", "review")
			}
			waitFor(t, func() bool { return !*h.Do(ctx, Request{Op: "status", Session: "one"}).Authorized })
			req := connect("one")
			switch mode {
			case "idle":
				s.localTurn("afterIdle", "review")
			case "ref", "session", "all":
				d := Request{Op: "disconnect"}
				if mode == "ref" {
					d.Ref = first.Ref
				} else if mode == "session" {
					d.Session = "one"
				} else {
					d.All = true
				}
				if r := h.Do(ctx, d); r.Status != "disconnected" {
					t.Fatal(r)
				}
			case "expiry":
				h.mu.Lock()
				h.prune(first.ExpiresAt)
				h.mu.Unlock()
			case "instance":
				s.mu.Lock()
				s.snap.Instance = "replacement"
				s.mu.Unlock()
			case "project":
				s.localTurn("other", "different")
			case "thread":
				req.Session = "two"
			case "agent":
				req.Agent = "other"
			}
			if mode == "idle" {
				r := h.Do(ctx, selfSend("review"))
				if !r.Reused || r.Status != "sent" || prompts != 1 || r.ExpiresAt != first.ExpiresAt {
					t.Fatal(r, prompts)
				}
				latest := notified(t, h, out, "review")
				old.Text = "stale"
				h.Receive(old)
				h.Receive(latest)
				s.finish("", "local confirmation")
				if recv(t, s.submitted).text != latest.Text {
					t.Fatal("accepted an expired receipt")
				}
			} else if r := h.Do(ctx, req); r.Status != "connected" || r.Reused || r.Ref == first.Ref || prompts != 2 {
				t.Fatal(r, prompts)
			}
		})
	}
}

func TestImmediateLocalReconnect(t *testing.T) {
	for _, state := range []string{"running", "unknown", "listening", "notifying", "queued"} {
		t.Run(state, func(t *testing.T) {
			ctx := context.Background()
			s := fixture()
			h, out := hub(t, fakeAgent{"one": s})
			h.poll = time.Hour // Keep the old watcher between observations.
			first := h.Do(ctx, connect("one"))
			if first.Status != "connected" {
				t.Fatal(first)
			}
			h.mu.Lock()
			c := h.connections["test/one"]
			c.State = state
			if state == "listening" {
				h.startIdle("test/one", c)
			}
			h.mu.Unlock()
			if r := h.Do(ctx, connect("one")); r.Code != "ALREADY_CONNECTED" {
				t.Fatal(r)
			}
			s.finish("", "previous answer")
			s.localTurn("new", "review")
			r := h.Do(ctx, connect("one"))
			if state == "queued" || state == "notifying" {
				if r.Code != "ALREADY_CONNECTED" || c.ctx.Err() != nil {
					t.Fatal(r)
				}
				return
			}
			if r.Status != "connected" || !r.Reused || r.ExpiresAt != first.ExpiresAt || c.ctx.Err() == nil || len(out) != 0 {
				t.Fatal(r)
			}
		})
	}
}

type grantCheckIM struct {
	testIM
	verify func(context.Context) error
}

func (ch grantCheckIM) Verify(ctx context.Context) error { return ch.verify(ctx) }

func TestReuseRechecksIdentityAndRevocation(t *testing.T) {
	for _, mode := range []string{"identity", "disconnect", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s := fixture()
			h, out := hub(t, fakeAgent{"one": s, "other": fixture()})
			started := make(chan struct{})
			h.channel = grantCheckIM{h.channel.(testIM), func(ctx context.Context) error {
				close(started)
				if mode == "identity" {
					return context.Canceled
				}
				<-ctx.Done()
				return ctx.Err()
			}}
			other := h.Do(ctx, connect("other"))
			first := h.Do(ctx, connect("one"))
			s.localTurn("new", "review")
			waitFor(t, func() bool { return !*h.Do(ctx, Request{Op: "status", Session: "one"}).Authorized })
			result := make(chan *Result, 1)
			request, cancel := context.WithCancel(ctx)
			defer cancel()
			go func() { result <- h.Do(request, selfSend("do not deliver")) }()
			recv(t, started)
			if mode == "disconnect" {
				if got := h.Do(ctx, Request{Op: "disconnect", Ref: first.Ref}); got.Status != "disconnected" {
					t.Fatal(got)
				}
			} else if mode == "cancel" {
				cancel()
			}
			code := "INTERRUPTED"
			if mode == "identity" {
				code = "IDENTITY_UNVERIFIED"
			}
			got := recv(t, result)
			status := h.Do(ctx, Request{Op: "status", Session: "one"})
			if got.Code != code || len(out) != 0 || status.SessionAuthorized != (mode == "cancel") || *status.Authorized {
				t.Fatalf("result=%+v status=%+v", got, status)
			}
			if active := h.Do(ctx, Request{Op: "status", Session: "other"}); !*active.Authorized || active.Ref != other.Ref {
				t.Fatal("unrelated session lost", active)
			}
		})
	}
}

func TestTakeoverDuringFinalCheck(t *testing.T) {
	for _, mode := range []string{"new turn", "steer", "queue", "project", "answer changed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s := fixture()
			h, out := hub(t, fakeAgent{"one": s})
			h.channel = grantCheckIM{h.channel.(testIM), func(context.Context) error {
				s.mu.Lock()
				defer s.mu.Unlock()
				switch mode {
				case "new turn":
					s.snap.Turn = "next"
					s.snap.Status = "inProgress"
				case "steer":
					s.snap.Inputs = append(s.snap.Inputs, agent.Input{Text: "local input"})
				case "queue":
					s.snap.Queue = []agent.Submission{{QueueID: "local"}}
				case "project":
					s.snap.Project = "another"
				case "answer changed":
					s.snap.Final = "different"
				}
				return nil
			}}
			first := h.Do(ctx, connect("one"))
			s.finish("", "previous answer")
			status := func() *Result { return h.Do(ctx, Request{Op: "status", Session: "one"}) }
			waitFor(t, func() bool { return !*status().Authorized })
			keep := mode != "project" && mode != "answer changed"
			got := status()
			if len(out) != 0 || got.SessionAuthorized != keep || keep && (got.Ref != first.Ref || got.ExpiresAt != first.ExpiresAt) {
				t.Fatalf("status=%+v sent=%d", got, len(out))
			}
		})
	}
}

func TestExplicitReconnectAfterSteer(t *testing.T) {
	ctx := context.Background()
	s := fixture()
	h, out := hub(t, fakeAgent{"one": s})
	h.poll = 100 * time.Millisecond
	first := h.Do(ctx, connect("one"))
	s.mu.Lock()
	s.snap.Inputs = append(s.snap.Inputs, agent.Input{ClientID: "extra", Text: "check this too and notify me"})
	s.mu.Unlock()
	next := h.Do(ctx, connect("one"))
	if next.Status != "connected" || !next.Reused || next.Ref != first.Ref || next.ExpiresAt != first.ExpiresAt {
		t.Fatal(next)
	}
	if got := h.Do(ctx, connect("one")); got.Code != "ALREADY_CONNECTED" {
		t.Fatal(got)
	}
	s.finish("", "updated")
	notified(t, h, out, "updated")
	h.Close()
	if len(out) != 0 {
		t.Fatal("duplicate notification")
	}
}

type unconfirmedIM struct{ pausedIM }

func (im unconfirmedIM) Send(ctx context.Context, target Target, text, id string) (Receipt, *Result) {
	im.pausedIM.Send(ctx, target, text, id)
	return Receipt{}, Error("SEND_UNCONFIRMED")
}

func TestReconnectDuringDelivery(t *testing.T) {
	for _, mode := range []string{"notify", "direct", "changed", "cancel", "disconnect", "stop", "unconfirmed"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s := fixture()
			h, out := hub(t, fakeAgent{"one": s})
			slow := pausedIM{h.channel.(testIM), make(chan struct{})}
			h.channel = slow
			if mode == "unconfirmed" {
				h.channel = unconfirmedIM{slow}
			}
			direct := make(chan *Result, 1)
			if mode == "direct" {
				go func() { direct <- h.Do(ctx, selfSend("second")) }()
			} else {
				if got := h.Do(ctx, connect("one")); got.Status != "connected" {
					t.Fatal(got)
				}
				s.finish("", "second")
			}
			old := recv(t, out)
			status := func() *Result { return h.Do(ctx, Request{Op: "status", Session: "one"}) }
			first := status()
			s.localTurn("next", "review")
			read := make(chan struct{})
			s.mu.Lock()
			s.readOnce = read
			s.mu.Unlock()
			req, cancel := context.WithCancel(ctx)
			defer cancel()
			result := make(chan *Result, 1)
			go func() { result <- h.Do(req, connect("one")) }()
			recv(t, read) // The old worker is still waiting for its receipt.
			if got := h.Do(ctx, connect("one")); got.Code != "ALREADY_CONNECTED" {
				t.Fatal("duplicate waiter", got)
			}
			switch mode {
			case "changed":
				s.localTurn("private", "review")
			case "cancel":
				cancel()
				if got := recv(t, result); got.Code != "INTERRUPTED" || !*status().Authorized {
					t.Fatal(got)
				}
				close(slow.ready)
				return
			case "disconnect":
				h.Do(ctx, Request{Op: "disconnect", Ref: first.Ref})
			case "stop":
				h.Receive(Event{ID: NewID(), Sender: "owner", Chat: "private", Parent: old.key, Text: "/stop"})
			}
			close(slow.ready)
			if mode == "direct" {
				if got := recv(t, direct); got.Status != "sent" {
					t.Fatal(got)
				}
			}
			got := recv(t, result)
			switch mode {
			case "notify", "direct":
				if got.Status != "connected" || !got.Reused || got.Ref != first.Ref || got.ExpiresAt != first.ExpiresAt {
					t.Fatal(got)
				}
				s.finish("", "latest")
				notified(t, h, out, "latest")
			case "changed":
				if got.Code != "SESSION_CHANGED" || !status().SessionAuthorized {
					t.Fatal(got)
				}
			default:
				if got.Code != "INTERRUPTED" || status().SessionAuthorized {
					t.Fatal(got)
				}
			}
			h.Close()
			if len(out) != 0 || len(s.submitted) != 0 {
				t.Fatal("unexpected delivery")
			}
		})
	}
}
