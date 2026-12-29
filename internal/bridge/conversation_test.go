package bridge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"mazai/internal/agent"
)

type fakeAgent map[string]*fakeSession

func (a fakeAgent) Open(_ context.Context, id string) (agent.Session, error) {
	s := a[id]
	if s == nil {
		return nil, errors.New("not found")
	}
	return s, nil
}

type submission struct{ key, text string }
type fakeSession struct {
	mu        sync.Mutex
	snap      agent.Snapshot
	readOnce  chan struct{}
	submitted chan submission
	withdrawn chan string
}

func fixture() *fakeSession {
	return &fakeSession{snap: agent.Snapshot{Project: "review", Turn: "initial", Status: "interrupted", Inputs: []agent.Input{{Text: "local"}}}, submitted: make(chan submission, 4), withdrawn: make(chan string, 4)}
}
func (s *fakeSession) Read(context.Context) (agent.Snapshot, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.readOnce != nil {
		close(s.readOnce)
		s.readOnce = nil
	}
	return s.snap, nil
}
func (s *fakeSession) Submit(ctx context.Context, in agent.Input) (string, error) {
	s.mu.Lock()
	s.snap.Queue = []agent.Submission{{QueueID: "q", Input: in}}
	s.mu.Unlock()
	s.submitted <- submission{in.ClientID, in.Text}
	return "q", nil
}
func (s *fakeSession) Withdraw(ctx context.Context, sub agent.Submission) error {
	s.withdrawn <- sub.Input.ClientID
	return nil
}
func (s *fakeSession) Close() {}
func (s *fakeSession) finish(key, text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if key != "" {
		s.snap.Previous = s.snap.Turn
		s.snap.Turn = NewID()
		in := agent.Input{ClientID: key}
		if len(s.snap.Queue) > 0 {
			in.Text = s.snap.Queue[0].Input.Text
		}
		s.snap.Inputs = []agent.Input{in}
		s.snap.Queue = nil
	}
	s.snap.Status = "completed"
	s.snap.Final = text
}

type testIM struct {
	Demo
	sent chan submission
}

func (ch testIM) Send(ctx context.Context, t Target, text, id string) (Receipt, *Result) {
	if t.Name != "me" {
		return Receipt{}, Error("NOT_SELF")
	}
	ch.sent <- submission{id, text}
	return Receipt{ID: id, Chat: "private"}, nil
}
func hub(t *testing.T, a fakeAgent) (*Hub, chan submission) {
	t.Helper()
	im := testIM{sent: make(chan submission, 12)}
	h := New(im, "owner", false, func(context.Context, string, string) *Result { return nil })
	h.poll = 5 * time.Millisecond
	h.Agents = map[string]agent.Adapter{"test": a}
	t.Cleanup(h.Close)
	return h, im.sent
}
func connect(id string) Request { return Request{Op: "connect", Agent: "test", Session: id} }
func recv[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case x := <-ch:
		return x
	case <-time.After(2 * time.Second):
		t.Fatal("timeout")
	}
	var zero T
	return zero
}
func waitFor(t *testing.T, fn func() bool) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); {
		if fn() {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("condition never satisfied")
}
func notified(t *testing.T, h *Hub, ch chan submission, expected string) Event {
	t.Helper()
	m := recv(t, ch)
	if m.text != expected {
		t.Fatal(m)
	}
	waitFor(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		for _, c := range h.connections {
			if c.receipt.ID == m.key {
				return true
			}
		}
		return false
	})
	return Event{ID: NewID(), Chat: "private", Parent: m.key, Sender: "owner", Text: "follow up"}
}
func TestIsolationAndMultipleTurns(t *testing.T) {
	a, b := fixture(), fixture()
	h, out := hub(t, fakeAgent{"one": a, "two": b})
	ctx := context.Background()
	for _, id := range []string{"one", "two"} {
		if r := h.Do(ctx, connect(id)); r.Status != "connected" {
			t.Fatal(r)
		}
	}
	a.finish("", "review\n")
	e := notified(t, h, out, "review\n")
	for _, bad := range []Event{
		{ID: e.ID, Chat: e.Chat, Parent: e.Parent, Sender: "other", Text: "wrong sender"},
		{ID: e.ID, Chat: "other", Parent: e.Parent, Sender: e.Sender, Text: "wrong chat"},
		{ID: e.ID, Chat: e.Chat, Parent: "wrong", Sender: e.Sender, Text: "wrong parent"},
	} {
		h.Receive(bad)
	}
	h.Receive(e)
	h.Receive(e)
	next := e
	next.ID = NewID()
	next.Text = "second"
	h.Receive(next)
	first := recv(t, a.submitted)
	if first.text != e.Text || len(a.submitted) != 0 || len(b.submitted) != 0 {
		t.Fatal("misrouted")
	}
	a.finish(first.key, "result")
	notified(t, h, out, "result")
	second := recv(t, a.submitted)
	if second.text != next.Text || first.key == second.key {
		t.Fatal(second)
	}
	a.finish(second.key, "third")
	last := notified(t, h, out, "third")
	e.ID = NewID()
	h.Receive(e)
	last.Text = "结束"
	h.Receive(last)
	b.finish("", "unrelated")
	other := notified(t, h, out, "unrelated")
	h.Receive(other)
	if recv(t, b.submitted).text != other.Text || len(a.submitted) != 0 {
		t.Fatal("crossed sessions")
	}
	rows := h.Do(ctx, Request{Op: "sessions"}).Sessions
	if len(rows) != 1 {
		t.Fatal(rows)
	}
	h.Do(ctx, Request{Op: "disconnect", Ref: rows[0].Ref})
	if len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 0 {
		t.Fatal("still connected")
	}
}

func TestIdleTimeoutAfterEachResult(t *testing.T) {
	s := fixture()
	h, out := hub(t, fakeAgent{"one": s, "two": fixture()})
	ctx := context.Background()
	h.IdleTimeout = 200 * time.Millisecond
	closed := make(chan string, 2)
	h.Log = func(event, state, _, _ string, _ *Diagnostic) {
		if event == "connection" {
			closed <- state
		}
	}
	start := h.Do(ctx, connect("one"))
	other := h.Do(ctx, connect("two"))
	status := func() *Result {
		t.Helper()
		r := h.Do(ctx, Request{Op: "status", Session: "one"})
		if r.Lifetime == nil || r.ExpiresAt != start.ExpiresAt {
			t.Fatalf("authorization changed: %+v", r)
		}
		return r
	}
	if status().IdleExpiresAt != nil {
		t.Fatal("first task counted as idle")
	}
	s.finish("", "first")
	reply := notified(t, h, out, "first")
	first := status().IdleExpiresAt
	if first == nil {
		t.Fatal("missing first idle deadline")
	}
	h.Receive(reply)
	msg := recv(t, s.submitted)
	if status().IdleExpiresAt != nil {
		t.Fatal("queue time counted as idle")
	}

	s.mu.Lock()
	s.snap = agent.Snapshot{Project: "review", Turn: "next", Previous: "initial", Status: "inProgress", Inputs: []agent.Input{{ClientID: msg.key, Text: msg.text}}}
	s.mu.Unlock()
	waitFor(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		c := h.connections["test/one"]
		return c != nil && c.State == "running"
	})
	// Cross the previous deadline while the next task is still executing.
	time.Sleep(time.Until(*first) + 10*time.Millisecond)
	if status().IdleExpiresAt != nil {
		t.Fatal("running task counted as idle")
	}
	s.finish("", "second")
	latest := notified(t, h, out, "second")
	second := status().IdleExpiresAt
	if second == nil || !second.After(*first) {
		t.Fatal("no fresh deadline")
	}

	duplicate := latest
	duplicate.ID = reply.ID
	h.Receive(duplicate)
	reply.ID = NewID()
	h.Receive(reply) // superseded receipt
	if got := status().IdleExpiresAt; got == nil || !got.Equal(*second) {
		t.Fatal("invalid reply extended idle time")
	}
	// No incoming event or status query is needed to disconnect.
	if reason := recv(t, closed); reason != "idle_timeout" {
		t.Fatal(reason)
	}
	h.Receive(latest)
	rows := h.Do(ctx, Request{Op: "sessions"}).Sessions
	if len(rows) != 2 || len(s.submitted) != 0 {
		t.Fatal("late reply or wrong connection expired")
	}
	for _, row := range rows {
		if row.Ref == other.Ref && row.State == "authorized" || row.Ref == start.Ref && (row.State != "authorized" || row.IdleExpiresAt != nil) {
			t.Fatal("wrong authorization after idle timeout", row)
		}
	}
}

func TestAuthorizationDeadlineWins(t *testing.T) {
	s := fixture()
	h, out := hub(t, fakeAgent{"one": s})
	if h.IdleTimeout != 30*time.Minute {
		t.Fatal(h.IdleTimeout)
	}
	h.AuthorizationTTL = 15 * time.Minute
	ctx := context.Background()
	r := h.Do(ctx, connect("one"))
	s.finish("", "done")
	notified(t, h, out, "done")
	rows := h.Do(ctx, Request{Op: "sessions"}).Sessions
	if len(rows) != 1 || rows[0].IdleExpiresAt != nil || rows[0].ExpiresAt != r.ExpiresAt {
		t.Fatal(rows)
	}
	h.mu.Lock()
	h.prune(r.ExpiresAt)
	h.mu.Unlock()
	if len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 0 {
		t.Fatal("idle timeout extended authorization")
	}
}

func TestDisconnectAndExpiryWithdrawUnclaimed(t *testing.T) {
	for _, mode := range []string{"disconnect", "expiry", "close", "takeover"} {
		t.Run(mode, func(t *testing.T) {
			a := fixture()
			h, out := hub(t, fakeAgent{"one": a})
			if mode == "expiry" {
				h.AuthorizationTTL = 180 * time.Millisecond
			}
			ctx := context.Background()
			h.Do(ctx, connect("one"))
			a.finish("", "done")
			e := notified(t, h, out, "done")
			h.Receive(e)
			msg := recv(t, a.submitted)
			switch mode {
			case "disconnect":
				h.Do(ctx, Request{Op: "disconnect", All: true})
			case "close":
				h.Close()
			case "takeover":
				a.finish("local", "do not forward")
			}
			if k := recv(t, a.withdrawn); k != msg.key {
				t.Fatal("wrong withdrawal")
			}
			h.Receive(e)
			h.Close()
			if len(out) != 0 || len(a.submitted) != 0 {
				t.Fatal("delivery after termination")
			}
		})
	}
}
func TestNoHistoryOrUnmatchedOutput(t *testing.T) {
	for i, mutation := range []func(*agent.Snapshot){
		func(s *agent.Snapshot) { s.Inputs = []agent.Input{{Text: "local"}, {Text: "steer"}} },
		func(s *agent.Snapshot) { s.Turn = "other" },
		func(s *agent.Snapshot) { s.Queue = []agent.Submission{{QueueID: "local"}} },
		func(s *agent.Snapshot) { s.Status = "failed" },
	} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			a := fixture()
			h, out := hub(t, fakeAgent{"one": a})
			ctx := context.Background()
			if h.Do(ctx, connect("one")).Status != "connected" {
				t.Fatal()
			}
			a.mu.Lock()
			a.snap.Final = "private"
			a.snap.Status = "completed"
			mutation(&a.snap)
			a.mu.Unlock()
			waitFor(t, func() bool { return !*h.Do(ctx, Request{Op: "status", Session: "one"}).Authorized })
			if len(out) != 0 {
				t.Fatal("unrelated output")
			}
		})
	}
}
func TestApprovalScope(t *testing.T) {
	a := fixture()
	h, out := hub(t, fakeAgent{"one": a})
	ctx := context.Background()
	if h.Do(ctx, connect("absent")).Code != "AGENT_UNAVAILABLE" {
		t.Fatal()
	}
	h.approve = func(ctx context.Context, label, project string) *Result {
		if project != "review" || label != "test/one" {
			t.Error("missing session identity")
		}
		return Error("CONNECT_DENIED")
	}
	if h.Do(ctx, connect("one")).Code != "CONNECT_DENIED" {
		t.Fatal()
	}
	h.approve = func(context.Context, string, string) *Result { a.finish("local", "private"); return nil }
	if h.Do(ctx, connect("one")).Code != "SESSION_CHANGED" {
		t.Fatal()
	}
	if h.Do(ctx, connect("one")).Code != "ACTIVE_TURN_REQUIRED" || len(out) != 0 {
		t.Fatal("history replay")
	}
}
func TestPendingApprovalCanBeCancelled(t *testing.T) {
	h, _ := hub(t, fakeAgent{"one": fixture()})
	started := make(chan struct{})
	h.approve = func(ctx context.Context, _, _ string) *Result {
		close(started)
		<-ctx.Done()
		return Error("INTERRUPTED")
	}
	done := make(chan *Result, 1)
	go func() { done <- h.Do(context.Background(), connect("one")) }()
	recv(t, started)
	if h.Do(context.Background(), connect("one")).Code != "ALREADY_CONNECTED" {
		t.Fatal()
	}
	h.Do(context.Background(), Request{Op: "disconnect", All: true})
	if recv(t, done).Code != "INTERRUPTED" {
		t.Fatal()
	}
}

type pausedIM struct {
	testIM
	ready chan struct{}
}

func (p pausedIM) Send(ctx context.Context, t Target, text, id string) (Receipt, *Result) {
	r, e := p.testIM.Send(ctx, t, text, id)
	if text == "second" {
		select {
		case <-p.ready:
		case <-ctx.Done():
		}
	}
	return r, e
}

func TestEarlyReplyOverflow(t *testing.T) {
	for _, tc := range []struct{ name, parent, last string }{
		{"stop", "", "/stop"},
		{"ordinary reply", "", "continue"},
		{"unrelated candidates", "unknown", "/stop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			s := fixture()
			ch := pausedIM{testIM{sent: make(chan submission, 1)}, make(chan struct{})}
			h := New(ch, "owner", false, func(context.Context, string, string) *Result { return nil })
			defer h.Close()
			h.poll = time.Millisecond
			h.Agents = map[string]agent.Adapter{"test": fakeAgent{"one": s, "two": fixture()}}
			h.Do(ctx, connect("one"))
			other := h.Do(ctx, connect("two"))
			s.finish("", "second")
			receipt := recv(t, ch.sent)
			e := Event{Sender: "owner", Chat: "private", Parent: receipt.key, Text: "run"}
			if tc.parent != "" {
				e.Parent = tc.parent
			}
			for i := 0; i < inboxLimit; i++ {
				e.ID = NewID()
				h.Receive(e)
			}
			h.Receive(e) // Replaying a message at the limit must not revoke access.
			if len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 2 {
				t.Fatal("premature disconnect")
			}
			e.ID, e.Parent, e.Text = NewID(), receipt.key, tc.last
			h.Receive(e)
			rows := h.Do(ctx, Request{Op: "sessions"}).Sessions
			if len(rows) != 1 || rows[0].Ref != other.Ref {
				t.Fatalf("expected only the other connection to survive, got %d", len(rows))
			}
			close(ch.ready)
			h.Close()
			if len(s.submitted) != 0 {
				t.Fatal("submitted after overflow")
			}
		})
	}
}

func TestRepliesDuringNotification(t *testing.T) {
	s := fixture()
	ch := pausedIM{testIM{sent: make(chan submission, 10)}, make(chan struct{})}
	h := New(ch, "owner", false, func(context.Context, string, string) *Result { return nil })
	defer h.Close()
	h.poll = time.Millisecond
	h.Agents = map[string]agent.Adapter{"test": fakeAgent{"one": s}}
	h.Do(context.Background(), connect("one"))
	s.finish("", "first")
	old := notified(t, h, ch.sent, "first")
	h.Receive(old)
	msg := recv(t, s.submitted)
	s.finish(msg.key, "second")
	nr := recv(t, ch.sent)
	status := func() *Result { return h.Do(context.Background(), Request{Op: "status", Session: "one"}) }
	if status().IdleExpiresAt != nil {
		t.Fatal("notification time counted as idle")
	}
	first := old
	first.ID = NewID()
	first.Parent = nr.key
	first.Text = "1-new"
	second := old
	second.ID = NewID()
	second.Text = "2-old"
	third := first
	third.ID, third.Text = NewID(), "3-new"
	h.Receive(first)
	h.Receive(first)
	h.Receive(second)
	h.Receive(third)
	close(ch.ready)
	m := recv(t, s.submitted)
	if status().IdleExpiresAt != nil {
		t.Fatal("buffered reply counted as idle")
	}
	if m.text != first.Text {
		t.Fatal("first to execute:", m.text)
	}
	s.finish(m.key, "third")
	if next := recv(t, s.submitted); next.text != third.Text {
		t.Fatal("stale or duplicate reply:", next.text)
	}
}

func TestLocalEditEndsConnection(t *testing.T) {
	for _, mode := range []string{"edited", "replaced", "claimed before poll"} {
		t.Run(mode, func(t *testing.T) {
			s := fixture()
			h, out := hub(t, fakeAgent{"one": s})
			ctx := context.Background()
			h.Do(ctx, connect("one"))
			s.finish("", "done")
			h.Receive(notified(t, h, out, "done"))
			msg := recv(t, s.submitted)
			s.mu.Lock()
			q := s.snap.Queue[0]
			switch mode {
			case "edited":
				q.Input.Text = "local"
				s.snap.Queue = []agent.Submission{q}
			case "replaced":
				q.QueueID = "another"
				s.snap.Queue = []agent.Submission{q}
			case "claimed before poll":
				s.snap = agent.Snapshot{Project: "review", Previous: "initial", Turn: "new", Status: "completed",
					Inputs: []agent.Input{{ClientID: msg.key, Text: "local"}}, Final: "private"}
			}
			s.mu.Unlock()
			waitFor(t, func() bool { return !*h.Do(ctx, Request{Op: "status", Session: "one"}).Authorized })
			h.Close()
			if len(out) != 0 {
				t.Fatal("forwarded a locally modified task")
			}
		})
	}
}

func selfSend(text string) Request {
	return Request{Op: "send", Agent: "test", Session: "one", To: "me", Text: text}
}

func TestSelfSendBindsOriginalWithoutEcho(t *testing.T) {
	s := fixture()
	h, out := hub(t, fakeAgent{"one": s})
	ctx := context.Background()
	const original = "评审原文\n\n  **不要改写**\r\n"
	got := h.Do(ctx, selfSend(original))
	if got.Status != "sent" || got.Delivery != "confirmed" || got.Authorized == nil || !*got.Authorized || got.Ref == "" {
		t.Fatal(got)
	}
	e := notified(t, h, out, original)
	if r := h.Do(ctx, selfSend("duplicate")); r.Code != "ALREADY_CONNECTED" {
		t.Fatal(r)
	}
	// The real host can still show an interrupted snapshot during this turn.
	h.Receive(e)
	h.Receive(e)
	if r := h.Do(ctx, Request{Op: "status", Session: "one"}); r.IdleExpiresAt != nil || len(s.submitted) != 0 {
		t.Fatal("reply submitted or idle timeout started during local turn")
	}
	s.finish("", "local delivery confirmation must stay private")
	sub := recv(t, s.submitted)
	if sub.text != e.Text || len(out) != 0 {
		t.Fatal("unexpected local echo or lost reply")
	}
	s.finish(sub.key, "remote result\n")
	next := notified(t, h, out, "remote result\n")
	next.Text = "another reply"
	waitFor(t, func() bool { return h.Do(ctx, Request{Op: "status", Session: "one"}).IdleExpiresAt != nil })
	e.ID = NewID()
	h.Receive(e)
	h.Receive(next)
	sub = recv(t, s.submitted)
	if sub.text != next.Text || len(s.submitted) != 0 {
		t.Fatal("stale reply accepted")
	}
}

func TestSelfSendLongFileAndEarlyReply(t *testing.T) {
	ctx := context.Background()
	s := fixture()
	h, _ := hub(t, fakeAgent{"one": s})
	ch := &fileSpy{}
	h.channel = ch
	e := Event{ID: "reply", Chat: "chat", Parent: "file", Sender: "owner", Text: "continue"}
	ch.onFile = func() { h.Receive(e); h.Receive(e) }
	body := strings.Repeat("x", TextLimit) + "\n"
	r := selfSend("")
	r.SetText([]byte(body))
	got := h.Do(ctx, r)
	if !got.FileSent || got.Authorized == nil || !*got.Authorized || len(ch.files) != 1 || string(ch.files[0].Data) != body || ch.files[0].Name != "message.md" {
		t.Fatal("attachment mismatch", got)
	}
	s.finish("", "do not send")
	if sub := recv(t, s.submitted); sub.text != e.Text || len(s.submitted) != 0 || len(ch.texts) != 0 {
		t.Fatal("failed to bind early reply")
	}
}

func TestSelfSendFailsClosed(t *testing.T) {
	ctx := context.Background()
	s := fixture()
	h, out := hub(t, fakeAgent{"one": s})
	deny := func(context.Context, string, string) *Result { return Error("CONNECT_DENIED") }
	h.approve = deny
	r := selfSend("private")
	if got := h.Do(ctx, r); got.Code != "CONNECT_DENIED" || len(out) != 0 {
		t.Fatal(got)
	}
	r.OneWay = true
	if got := h.Do(ctx, r); got.Status != "sent" || got.Authorized != nil {
		t.Fatal(got)
	}
	one := recv(t, out)
	h.Receive(Event{ID: "x", Parent: one.key, Chat: "private", Sender: "owner", Text: "no"})
	if len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 0 || len(s.submitted) != 0 {
		t.Fatal("one-way opened a connection")
	}
	h.approve = func(context.Context, string, string) *Result { return nil }
	r.OneWay = false
	h.channel = missingReceipt{}
	if got := h.Do(ctx, r); got.Code != "SEND_UNCONFIRMED" || got.Delivery != "uncertain" || len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 0 {
		t.Fatal(got)
	}
}

func TestSelfSendTakeoverOrExpiryDiscardsWaitingReply(t *testing.T) {
	for _, mode := range []string{"takeover", "expiry", "stop"} {
		t.Run(mode, func(t *testing.T) {
			s := fixture()
			h, out := hub(t, fakeAgent{"one": s})
			if mode == "expiry" {
				h.AuthorizationTTL = 100 * time.Millisecond
			}
			if got := h.Do(context.Background(), selfSend("message")); got.Status != "sent" {
				t.Fatal(got)
			}
			e := notified(t, h, out, "message")
			h.Receive(e)
			switch mode {
			case "takeover":
				s.finish("local", "local only")
			case "stop":
				e.ID = NewID()
				e.Text = "/stop"
				h.Receive(e)
			}
			waitFor(t, func() bool { return !*h.Do(context.Background(), Request{Op: "status", Session: "one"}).Authorized })
			h.Close()
			if len(s.submitted) != 0 || len(out) != 0 {
				t.Fatal("connection did not close safely")
			}
		})
	}
}

func TestSelfSendStopBeforeReceipt(t *testing.T) {
	s := fixture()
	h, _ := hub(t, fakeAgent{"one": s})
	ch := &fileSpy{}
	h.channel = ch
	ch.onFile = func() {
		h.Receive(Event{ID: "stop", Chat: "chat", Parent: "file", Sender: "owner", Text: "/stop"})
	}
	r := selfSend("")
	r.File = &File{Name: "report.pdf", Data: []byte("report")}
	result := h.Do(context.Background(), r)
	if result.Delivery != "confirmed" || result.Authorized == nil || *result.Authorized || len(h.Do(context.Background(), Request{Op: "sessions"}).Sessions) != 0 {
		t.Fatal("confirmed delivery misreported as a live connection", result)
	}
}
