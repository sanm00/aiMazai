package bridge

import (
	"context"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
)

func accepted(context.Context, string, string) *Result { return nil }

func authorize(t *testing.T, h *Hub, agent, session string) string {
	t.Helper()
	r := h.Do(context.Background(), Request{Op: "authorize", Agent: agent, Session: session})
	if r.Status != "authorized" {
		t.Fatal(r)
	}
	return r.Grant
}

func ask(t *testing.T, h *Hub, s string) string {
	t.Helper()
	authorize(t, h, "", s)
	r := h.Do(context.Background(), Request{Session: s, Op: "ask", Text: "question", Timeout: time.Hour})
	if r.Status != "waiting" || r.ID == "" {
		t.Fatal(r)
	}
	return r.ID
}
func TestIsolationAndDuplicate(t *testing.T) {
	ctx := context.Background()
	h := New(Demo{io.Discard}, "owner", false, accepted)
	if h.Do(ctx, Request{Session: "one", Op: "wait"}).Code != "SESSION_NOT_ALLOWED" {
		t.Fatal("no auth")
	}
	a, b := ask(t, h, "one"), ask(t, h, "two")
	wait := Request{Op: "wait", ID: a, Session: "one"}
	wrong := wait
	wrong.Session = "two"
	if h.Do(ctx, wrong).Code != "UNKNOWN_REQUEST" {
		t.Fatal("cross-session read")
	}
	h.Receive(Event{"1", "local", a, "other", "no"})
	h.Receive(Event{"2", "another", a, "owner", "no"})
	h.Receive(Event{"3", "local", "", "owner", "no"})
	if h.Do(ctx, wait).Status != "waiting" {
		t.Fatal("wrong event")
	}
	h.Receive(Event{"4", "local", a, "owner", "yes"})
	h.Receive(Event{"5", "local", a, "owner", "second"})
	h.Receive(Event{"4", "local", b, "owner", "duplicate"})
	if r := h.Do(ctx, wait); r.Content != "yes" || r.Status != "replied" {
		t.Fatal(r)
	}
	if r := h.Do(ctx, wait); r.Status != "consumed" || r.Content != "" {
		t.Fatal(r)
	}
	if r := h.Do(ctx, Request{Op: "wait", Session: "two", ID: b}); r.Status != "waiting" {
		t.Fatal(r)
	}
	h.Do(ctx, Request{Op: "revoke", Session: "two"})
	if r := h.Do(ctx, Request{Op: "wait", Session: "two", ID: b}); r.Code != "SESSION_NOT_ALLOWED" {
		t.Fatal(r)
	}
}
func TestTimeoutAndLocalTakeover(t *testing.T) {
	h := New(Demo{io.Discard}, "me", true, nil)
	ctx := context.Background()
	id := ask(t, h, "a")
	w := Request{Op: "wait", ID: id, Session: "a", Wait: time.Millisecond}
	if r := h.Do(ctx, w); r.Status != "waiting" || !r.Demo {
		t.Fatal(r)
	}
	h.Receive(Event{"1", "local", id, "me", "late"})
	h.Do(ctx, Request{Op: "cancel", Session: "a"})
	if r := h.Do(ctx, w); r.Status != "cancelled" || r.Content != "" {
		t.Fatal(r)
	}
	w.ID = ask(t, h, "a")
	next := ask(t, h, "a")
	if h.Do(ctx, w).Status != "waiting" {
		t.Fatal("new ask displaced a live request")
	}
	if r := h.Do(ctx, Request{Op: "cancel", Session: "a"}); r.Code != "REQUEST_ID_REQUIRED" {
		t.Fatal(r)
	}
	w.ID = next
	h.Prune(time.Now().Add(time.Hour))
	h.Receive(Event{"2", "local", next, "me", "late"})
	if r := h.Do(ctx, w); r.Status != "expired" || r.Content != "" {
		t.Fatal(r)
	}
}
func TestOnlyOneWaiterConsumes(t *testing.T) {
	h := New(Demo{io.Discard}, "user", true, nil)
	id := ask(t, h, "a")
	var wg sync.WaitGroup
	results := make(chan string, 12)
	for range cap(results) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- h.Do(context.Background(), Request{Op: "wait", Session: "a", ID: id, Wait: time.Second}).Status
		}()
	}
	h.Receive(Event{"reply", "local", id, "user", "ok"})
	wg.Wait()
	close(results)
	counts := map[string]int{}
	for status := range results {
		counts[status]++
	}
	if counts["replied"] != 1 || counts["consumed"] != 11 {
		t.Fatal(counts)
	}
}

type pushOnly struct{ Channel }

func TestPushOnly(t *testing.T) {
	h := New(pushOnly{Demo{io.Discard}}, "user", true, nil)
	if r := h.Do(context.Background(), Request{Op: "ask", Session: "a", Text: "hi", Timeout: time.Hour}); r.Code != "ASK_UNSUPPORTED" {
		t.Fatal(r)
	}
}

type slowChannel struct {
	Demo
	started chan struct{}
}

func (s slowChannel) Send(ctx context.Context, t Target, text, id string) (Receipt, *Result) {
	close(s.started)
	<-ctx.Done()
	return Receipt{}, Error("INTERRUPTED")
}
func TestRevokeWhileSending(t *testing.T) {
	ch := slowChannel{Demo{io.Discard}, make(chan struct{})}
	h := New(ch, "owner", false, accepted)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan *Result, 1)
	authorize(t, h, "", "one")
	go func() { done <- h.Do(ctx, Request{Op: "ask", Session: "one", Text: "ok?", Timeout: time.Hour}) }()
	select {
	case <-ch.started:
	case <-ctx.Done():
		t.Fatal("send never started")
	}
	h.Do(ctx, Request{Op: "revoke", Session: "one"})
	select {
	case r := <-done:
		if r.Status != "cancelled" {
			t.Fatal(r)
		}
	case <-ctx.Done():
		t.Fatal("revocation blocked during send")
	}
}

type gatedReply struct {
	Demo
	checking, release chan struct{}
}

func (g gatedReply) Verify(ctx context.Context) error {
	close(g.checking)
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.release:
		return nil
	}
}
func TestCancelDuringIdentityCheck(t *testing.T) {
	ch := gatedReply{Demo{io.Discard}, make(chan struct{}), make(chan struct{})}
	h := New(ch, "owner", false, accepted)
	id := ask(t, h, "one")
	h.Receive(Event{"1", "local", id, "owner", "late reply"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan *Result, 1)
	go func() { done <- h.Do(ctx, Request{Op: "wait", Session: "one", ID: id}) }()
	select {
	case <-ch.checking:
	case <-ctx.Done():
		t.Fatal("never rechecked")
	}
	h.Do(ctx, Request{Op: "cancel", Session: "one", ID: id})
	close(ch.release)
	if r := <-done; r.Status != "cancelled" || r.Content != "" {
		t.Fatal(r)
	}
}

func TestGraceDoesNotExtendOnPollOrReply(t *testing.T) {
	h := New(Demo{io.Discard}, "me", true, nil)
	ctx := context.Background()
	id := ask(t, h, "a")
	check := Request{Op: "wait", Session: "a", ID: id}
	h.mu.Lock()
	p := h.requests[id]
	deadline := p.reconnectBy
	h.mu.Unlock()
	if deadline.IsZero() || h.Do(ctx, check).Status != "waiting" {
		t.Fatal("missing handoff")
	}
	h.Receive(Event{"1", "local", id, "me", "buffered"})
	h.mu.Lock()
	defer h.mu.Unlock()
	if p.reconnectBy != deadline || p.state != "replied" {
		t.Fatal("poll or reply changed the grace period")
	}
	p.expire(deadline)
	if p.state != "cancelled" || p.reply != "" || p.timer != nil {
		t.Fatal("buffered content survived disconnect")
	}
}

func TestWaitConnectionOwnership(t *testing.T) {
	h := New(Demo{io.Discard}, "me", true, nil)
	id := ask(t, h, "a")
	w := Request{Op: "wait", Session: "a", ID: id, Wait: time.Minute}
	start := func() (context.CancelFunc, <-chan *Result) {
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		done := make(chan *Result, 1)
		go func() { done <- h.Do(ctx, w) }()
		return cancel, done
	}
	first, a := start()
	second, b := start()
	deadline := time.Now().Add(2 * time.Second)
	for {
		h.mu.Lock()
		attached := h.requests[id].waiters == 2
		h.mu.Unlock()
		if attached {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("waiters did not connect")
		}
		time.Sleep(time.Millisecond)
	}
	if r := h.Do(context.Background(), Request{Op: "request_status", Session: "a", ID: id}); r.Status != "waiting" || r.ReconnectUntil != nil || r.Deadline == nil {
		t.Fatal(r)
	}
	first()
	if r := <-a; r.Code != "INTERRUPTED" {
		t.Fatal(r)
	}
	// An old timer firing after reconnect cannot cancel the other waiter.
	h.Prune(time.Now().Add(2 * reconnectGrace))
	second()
	if r := <-b; r.Code != "INTERRUPTED" {
		t.Fatal(r)
	}
	h.mu.Lock()
	p := h.requests[id]
	grace := p.reconnectBy
	h.mu.Unlock()
	if grace.IsZero() {
		t.Fatal("missing grace after last disconnect")
	}
	h.Prune(grace)
	h.Receive(Event{"1", "local", id, "me", "too late"})
	if r := h.Do(context.Background(), w); r.Status != "cancelled" || r.Content != "" {
		t.Fatal(r)
	}
}

func TestNewAskUnaffectedByOldGrace(t *testing.T) {
	h := New(Demo{io.Discard}, "me", true, nil)
	old := ask(t, h, "a")
	h.Do(context.Background(), Request{Op: "cancel", Session: "a", ID: old})
	next := ask(t, h, "a")
	h.mu.Lock()
	stale := h.requests[old]
	stale.expire(time.Now().Add(time.Minute))
	oldCleared := stale.timer == nil && stale.state == "cancelled"
	h.mu.Unlock()
	if !oldCleared {
		t.Fatal("cancelled request still active")
	}
	h.Receive(Event{"2", "local", next, "me", "new"})
	r := h.Do(context.Background(), Request{Op: "wait", Session: "a", ID: next, Wait: time.Minute})
	if r.Status != "replied" || r.Content != "new" {
		t.Fatal(r)
	}
}

func TestAnonymousAndNamedGrants(t *testing.T) {
	prompts := 0
	h := New(Demo{io.Discard}, "me", false, func(context.Context, string, string) *Result { prompts++; return nil })
	grants := map[string]string{}
	do := func(agent, session, op, id string) *Result {
		grant := grants[id]
		if op == "ask" {
			grant = authorize(t, h, agent, session)
		}
		res := h.Do(context.Background(), Request{Op: op, Agent: agent, Session: session, ID: id, Grant: grant, Text: "question", Timeout: time.Hour})
		if op == "ask" {
			grants[res.ID] = grant
		}
		return res
	}
	one := do("cursor", "", "ask", "")
	two := do("cursor", "", "ask", "")
	if prompts != 2 || one.Status != "waiting" || two.Status != "waiting" || one.ID == two.ID || *do("cursor", "", "status", "").Authorized {
		t.Fatal("anonymous approval reused")
	}
	if do("cursor", "", "cancel", "").Code != "REQUEST_ID_REQUIRED" || do("cursor", "", "revoke", "").Code != "SESSION_REQUIRED" {
		t.Fatal("unscoped operation allowed")
	}
	if do("other", "", "cancel", two.ID).Code != "UNKNOWN_REQUEST" {
		t.Fatal("cross-agent cancel")
	}
	if do("cursor", "", "cancel", one.ID).Status != "cancelled" {
		t.Fatal("cancel failed")
	}
	h.Receive(Event{"e", "local", two.ID, "me", "ok"})
	if do("cursor", "", "wait", two.ID).Content != "ok" {
		t.Fatal("other ask cancelled")
	}

	a := do("agent-a", "same", "ask", "")
	b := do("agent-b", "same", "ask", "")
	c := do("agent-a", "same", "ask", "")
	if prompts != 4 || do("agent-a", "same", "cancel", "").Code != "REQUEST_ID_REQUIRED" {
		t.Fatal("wrong named grant or fan-out")
	}
	if do("agent-b", "same", "wait", a.ID).Code != "UNKNOWN_REQUEST" {
		t.Fatal("leaked result")
	}
	if do("agent-a", "same", "cancel", c.ID).Status != "cancelled" || do("agent-a", "same", "wait", a.ID).Status != "waiting" {
		t.Fatal("other ask cancelled")
	}
	do("agent-a", "same", "revoke", "")
	if *do("agent-a", "same", "status", "").Authorized || !*do("agent-b", "same", "status", "").Authorized || do("agent-b", "same", "wait", b.ID).Status != "waiting" {
		t.Fatal("revoked other agent")
	}
}

type parallelChannel struct {
	Demo
	started chan string
	release chan struct{}
}

func (c parallelChannel) Send(ctx context.Context, _ Target, text, id string) (Receipt, *Result) {
	c.started <- id
	select {
	case <-ctx.Done():
		return Receipt{}, Error("INTERRUPTED")
	case <-c.release:
		return Receipt{ID: id, Chat: "local"}, nil
	}
}
func TestConcurrentAnonymousEarlyReplies(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ch := parallelChannel{Demo{io.Discard}, make(chan string, 2), make(chan struct{})}
	h := New(ch, "me", false, accepted)
	type turn struct {
		result *Result
		grant  string
	}
	results := make(chan turn, 2)
	for range 2 {
		grant := authorize(t, h, "", "")
		go func() {
			results <- turn{h.Do(ctx, Request{Op: "ask", Grant: grant, Timeout: time.Minute, Text: "test"}), grant}
		}()
	}
	for range 2 {
		select {
		case id := <-ch.started:
			// Repeated events must not fill the bounded early reply queue.
			for range 64 {
				h.Receive(Event{"duplicate", "local", "unrelated", "me", "ignored"})
			}
			h.Receive(Event{NewID(), "local", id, "me", "reply-" + id})
		case <-ctx.Done():
			t.Fatal("one ask blocked a second ask")
		}
	}
	close(ch.release)
	for range 2 {
		result := <-results
		r := result.result
		w := h.Do(ctx, Request{Op: "wait", ID: r.ID, Grant: result.grant})
		if r.Status != "waiting" || w.Content != "reply-"+r.ID {
			t.Fatal(r, w)
		}
	}
}

type targetRecorder struct {
	Demo
	targets []Target
	texts   []string
}

func (c *targetRecorder) Send(_ context.Context, target Target, text string, id string) (Receipt, *Result) {
	c.targets = append(c.targets, target)
	c.texts = append(c.texts, text)
	return Receipt{ID: id, Chat: "local"}, nil
}

func TestAskOwnerOnlyBeforeAndAfterApproval(t *testing.T) {
	calls := 0
	ch := &targetRecorder{}
	h := New(ch, "owner", false, func(context.Context, string, string) *Result { calls++; return nil })
	ctx := context.Background()
	q := Request{Op: "ask", Agent: "codex", Session: "review", Text: "question", Timeout: time.Hour}
	checkRejected := func(expected int) {
		t.Helper()
		for _, target := range []Target{{Name: "Sam"}, {Name: "sam@example.com"}, {Department: "sales"}, {Name: "me", Department: "sales"}} {
			attempt := q
			attempt.To, attempt.Department = target.Name, target.Department
			if r := h.Do(ctx, attempt); r.Code != "ASK_SELF_ONLY" || r.ID != "" {
				t.Fatalf("unexpected result for %v: %+v", target, r)
			}
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if calls != expected || len(ch.targets) != expected || len(h.requests) != expected {
			t.Fatalf("prompts=%d sends=%d requests=%d", calls, len(ch.targets), len(h.requests))
		}
	}
	checkRejected(0)
	authorize(t, h, q.Agent, q.Session)
	allowed := h.Do(ctx, q)
	if allowed.Status != "waiting" || len(ch.targets) != 1 || ch.targets[0] != (Target{Name: "me"}) {
		t.Fatal(allowed, ch.targets)
	}
	checkRejected(1)
	h.Receive(Event{"r", "local", allowed.ID, "owner", "ok"})
	if result := h.Do(ctx, Request{Op: "wait", Agent: q.Agent, Session: q.Session, ID: allowed.ID}); result.Content != "ok" {
		t.Fatal(result)
	}
	q.Op, q.To = "send", "Sam"
	if result := h.Do(ctx, q); result.Status != "sent" || len(ch.targets) != 2 || ch.targets[1].Name != "Sam" || result.ID != "" {
		t.Fatal(result, ch.targets)
	}
}

func TestAskNotificationOnly(t *testing.T) {
	ctx := context.Background()
	ch := &targetRecorder{}
	prompts := 0
	newHub := func() *Hub {
		return New(ch, "owner", false, func(context.Context, string, string) *Result { prompts++; return nil })
	}
	h := newHub()
	q := Request{Op: "ask", Agent: "codex", Session: "one", Text: "done", Timeout: time.Hour}
	check := func() {
		t.Helper()
		count := len(ch.targets)
		n := prompts
		r := h.Do(ctx, q)
		if r.Status != "sent" || !r.NotificationOnly || r.ID != "" || n != prompts || len(h.requests) != 0 || len(ch.targets) != count+1 || ch.targets[count] != (Target{Name: "me"}) || !strings.Contains(ch.texts[count], "仅通知") || strings.Contains(ch.texts[count], "请引用") {
			t.Fatalf("unexpected fallback: %+v, %v", r, ch)
		}
	}
	check()
	authorize(t, h, q.Agent, "other")
	authorize(t, h, "cursor", q.Session)
	check()
	authorize(t, h, q.Agent, q.Session)
	h.Do(ctx, Request{Op: "revoke", Agent: q.Agent, Session: q.Session})
	check()
	authorize(t, h, q.Agent, q.Session)
	h = newHub()
	check()
}

func TestConversationGrantBoundaries(t *testing.T) {
	ctx := context.Background()
	ch := &targetRecorder{}
	h := New(ch, "owner", false, accepted)
	q := Request{Op: "ask", Agent: "cursor", Text: "done", Timeout: time.Hour}
	next := func() string { return authorize(t, h, q.Agent, "") }
	q.Grant = next()
	if !strings.HasPrefix(q.Grant, "grant_") {
		t.Fatal("missing conversation grant")
	}
	wrong := q
	wrong.Agent = "other"
	if r := h.Do(ctx, wrong); r.Code != "UNKNOWN_GRANT" {
		t.Fatal(r)
	}
	wrong = q
	wrong.To = "someone"
	if r := h.Do(ctx, wrong); r.Code != AskSelfOnly {
		t.Fatal(r)
	}
	if r := h.Do(ctx, q); r.Status != "waiting" || r.ID == "" || r.NotificationOnly || !strings.Contains(ch.texts[0], "请引用") {
		t.Fatal(r)
	}
	if r := h.Do(ctx, q); r.Code != "ASK_IN_PROGRESS" || len(ch.texts) != 1 {
		t.Fatal("overlapping question", r)
	}
	q.Grant = next()
	if r := h.Do(ctx, Request{Op: "revoke", Agent: q.Agent, Grant: q.Grant}); r.Status != "revoked" {
		t.Fatal(r)
	}
	if r := h.Do(ctx, q); r.Code != "UNKNOWN_GRANT" || len(ch.texts) != 1 {
		t.Fatal("revoked", r)
	}
	q.Grant = next()
	h.Prune(time.Now().Add(24 * time.Hour))
	if r := h.Do(ctx, q); r.Code != "UNKNOWN_GRANT" || len(ch.texts) != 1 {
		t.Fatal("expired", r)
	}
}

func TestConcurrentUseOfSingleGrant(t *testing.T) {
	h := New(Demo{io.Discard}, "owner", false, accepted)
	q := Request{Op: "ask", Agent: "cursor", Text: "result", Timeout: time.Hour, Grant: authorize(t, h, "cursor", "")}
	results := make(chan *Result, 2)
	for range 2 {
		go func() { results <- h.Do(context.Background(), q) }()
	}
	first, second := <-results, <-results
	if second.Status == "waiting" {
		first, second = second, first
	}
	if first.Status != "waiting" || second.Code != "ASK_IN_PROGRESS" || len(h.requests) != 1 {
		t.Fatal(first, second)
	}
}

func TestRequestStatusIsReadOnly(t *testing.T) {
	ctx := context.Background()
	h := New(Demo{io.Discard}, "owner", false, accepted)
	id := ask(t, h, "one")
	query := Request{Op: "request_status", ID: id, Session: "one"}
	first := h.Do(ctx, query)
	if first.Status != "waiting" || first.Delivery != "confirmed" || first.Deadline == nil || first.ReconnectUntil == nil || !first.ReconnectUntil.Before(*first.Deadline) {
		t.Fatal(first)
	}
	h.Receive(Event{"reply", "local", id, "owner", "private"})
	for _, wrong := range []Request{
		{Op: query.Op, ID: id, Session: "other"},
		{Op: query.Op, ID: id, Session: query.Session, Agent: "other"},
	} {
		if r := h.Do(ctx, wrong); r.Code != "UNKNOWN_REQUEST" || r.Content != "" || r.Deadline != nil {
			t.Fatal(r)
		}
	}
	for range 2 {
		r := h.Do(ctx, query)
		if r.Status != "reply_ready" || r.Content != "" || r.ReconnectUntil == nil || *r.ReconnectUntil != *first.ReconnectUntil {
			t.Fatal(r)
		}
	}
	if r := h.Do(ctx, Request{Op: "wait", Session: "one", ID: id}); r.Status != "replied" || r.Content != "private" {
		t.Fatal(r)
	}
	if r := h.Do(ctx, query); r.Status != "consumed" || r.Content != "" || r.ReconnectUntil != nil || r.Deadline != nil {
		t.Fatal(r)
	}
}

func TestStatusAndTakeoverBeforeDelivery(t *testing.T) {
	ctx := context.Background()
	for _, expire := range []bool{false, true} {
		h := New(Demo{io.Discard}, "owner", false, accepted)
		h.AuthorizationTTL = 10 * time.Second
		grant := authorize(t, h, "agent", "")
		q := h.Do(ctx, Request{Op: "ask", Agent: "agent", Grant: grant, Timeout: time.Hour, Text: "ok?"})
		h.Receive(Event{"event", "local", q.ID, "owner", "private"})
		query := Request{Op: "request_status", Agent: "agent", ID: q.ID, Grant: grant}
		ready := h.Do(ctx, query)
		if ready.Status != "reply_ready" || ready.ReconnectUntil == nil || ready.Deadline == nil || *ready.Deadline != *ready.ReconnectUntil {
			t.Fatal(ready)
		}
		if expire {
			h.Prune(*ready.Deadline)
		} else {
			h.Do(ctx, Request{Op: "cancel", Agent: "agent", ID: q.ID, Grant: grant})
		}
		h.Receive(Event{"late", "local", q.ID, "owner", "late"})
		for _, op := range []string{"request_status", "wait"} {
			query.Op = op
			r := h.Do(ctx, query)
			if r.Content != "" || r.ReconnectUntil != nil || (expire && r.Code != "AUTH_EXPIRED") || (!expire && r.Status != "cancelled") {
				t.Fatal(r)
			}
		}
	}
}

func TestApprovalDeadlineInterruptsSend(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ch := slowChannel{Demo{io.Discard}, make(chan struct{})}
	h := New(ch, "owner", false, accepted)
	h.AuthorizationTTL = 150 * time.Millisecond
	authorize(t, h, "agent", "one")
	r := h.Do(ctx, Request{Op: "ask", Agent: "agent", Session: "one", Text: "question", Timeout: time.Hour})
	if ctx.Err() != nil || r.Code != "AUTH_EXPIRED" || r.Delivery != "uncertain" {
		t.Fatal(r)
	}
}

type missingReceipt struct{ Demo }

func (missingReceipt) Send(context.Context, Target, string, string) (Receipt, *Result) {
	return Receipt{ID: "missing-chat"}, nil
}

func TestMissingReceiptNeverConfirmsDelivery(t *testing.T) {
	h := New(missingReceipt{Demo{io.Discard}}, "owner", true, nil)
	for _, r := range []Request{
		{Op: "send", To: "me", Text: "note"},
		{Op: "ask", Timeout: time.Minute, Text: "question"},
	} {
		got := h.Do(context.Background(), r)
		if got.Code != "SEND_UNCONFIRMED" || got.Delivery != "uncertain" || got.ID != "" || len(h.requests) != 0 {
			t.Fatal(got)
		}
	}
}
