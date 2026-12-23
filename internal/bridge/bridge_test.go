package bridge

import (
	"context"
	"io"
	"sync"
	"testing"
	"time"
)

func ask(t *testing.T, h *Hub, s string) string {
	t.Helper()
	r := h.Do(context.Background(), Request{Session: s, Op: "ask", Text: "question", Timeout: time.Hour})
	if r.Status != "waiting" || r.ID == "" {
		t.Fatal(r)
	}
	return r.ID
}
func TestIsolationAndDuplicate(t *testing.T) {
	ctx := context.Background()
	h := New(Demo{io.Discard}, "owner", false)
	if h.Do(ctx, Request{Session: "one", Op: "ask"}).Code != "SESSION_NOT_ALLOWED" {
		t.Fatal("no auth")
	}
	h.Authorize("one", true)
	h.Authorize("two", true)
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
	h.Authorize("two", false)
	h.Authorize("two", true)
	if r := h.Do(ctx, Request{Op: "wait", Session: "two", ID: b}); r.Status != "cancelled" {
		t.Fatal(r)
	}
}
func TestTimeoutAndLocalTakeover(t *testing.T) {
	h := New(Demo{io.Discard}, "me", true)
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
	if h.Do(ctx, w).Status != "cancelled" {
		t.Fatal("previous request survived")
	}
	w.ID = next
	h.Prune(time.Now().Add(time.Hour))
	h.Receive(Event{"2", "local", next, "me", "late"})
	if r := h.Do(ctx, w); r.Status != "expired" || r.Content != "" {
		t.Fatal(r)
	}
}
func TestOnlyOneWaiterConsumes(t *testing.T) {
	h := New(Demo{io.Discard}, "user", true)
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
	h := New(pushOnly{Demo{io.Discard}}, "user", true)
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
	h := New(ch, "owner", false)
	h.Authorize("one", true)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	done := make(chan *Result, 1)
	go func() { done <- h.Do(ctx, Request{Op: "ask", Session: "one", Text: "ok?", Timeout: time.Hour}) }()
	select {
	case <-ch.started:
	case <-ctx.Done():
		t.Fatal("send never started")
	}
	h.Authorize("one", false)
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
	h := New(ch, "owner", false)
	h.Authorize("one", true)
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
