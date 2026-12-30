package bridge

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"mazai/internal/agent"
)

func earlyFixture(t *testing.T, host string) (*Hub, *fakeSession, Request, Request) {
	h, _ := hub(t, nil)
	s := fixture()
	s.snap.Project = "/review"
	s.snap.Inputs = []agent.Input{{Text: "由马仔接管"}}
	h.Agents[host] = fakeAgent{"s": s}
	p := &Prompt{Project: s.snap.Project, Turn: s.snap.Turn, Digest: PromptDigest(s.snap.Inputs[0].Text)}
	if host == "deepseek" {
		p.Turn, p.Instance, p.Message = "", "inst", "msg"
		s.snap.Instance = p.Instance
		s.snap.Inputs = []agent.Input{{ClientID: "local:msg", Text: p.Digest}}
	}
	return h, s, Request{Op: "prepare", Agent: host, Session: "s", Early: p}, Request{Op: "connect", Agent: host, Session: "s"}
}

func TestEarlyApproval(t *testing.T) {
	for _, host := range []string{"codex", "deepseek"} {
		t.Run(host, func(t *testing.T) {
			h, _, pre, connect := earlyFixture(t, host)
			ctx := context.Background()
			started := make(chan string, 2)
			release := make(chan struct{})
			h.approve = func(ctx context.Context, key, project string) *Result {
				started <- key + project
				select {
				case <-ctx.Done():
					return Error("INTERRUPTED")
				case <-release:
					return nil
				}
			}
			for i := 0; i < 2; i++ {
				if r := h.Do(ctx, pre); r.Status != "pending" {
					t.Fatal(r)
				}
			}
			if key := recv(t, started); key != host+"/s/review" {
				t.Fatal(key)
			}
			if got := h.Do(ctx, Request{Op: "sessions"}); len(got.Sessions) != 0 || h.Listening.Load() {
				t.Fatal(got)
			}
			result := make(chan *Result, 1)
			go func() { result <- h.Do(ctx, connect) }()
			waitFor(t, func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.early) == 0 })
			if got := h.Do(ctx, pre); got.Code != "ALREADY_CONNECTED" {
				t.Fatal(got)
			}
			close(release)
			r := recv(t, result)
			if r.Status != "connected" || r.Reused || r.ExpiresAt.Sub(r.AuthorizedAt) != h.AuthorizationTTL {
				t.Fatal(r)
			}
			if got := h.Do(ctx, pre); got.Status != "authorized" || len(started) != 0 {
				t.Fatal(got)
			}
		})
	}
}

func TestEarlyDecisionBeforeConnect(t *testing.T) {
	for _, code := range []string{"CONNECT_DENIED", "CONNECT_TIMEOUT", ""} {
		t.Run(code, func(t *testing.T) {
			h, _, pre, connect := earlyFixture(t, "codex")
			ctx := context.Background()
			var calls atomic.Int32
			h.approve = func(context.Context, string, string) *Result {
				calls.Add(1)
				if code != "" {
					return Error(code)
				}
				return nil
			}
			h.Do(ctx, pre)
			h.mu.Lock()
			e := h.early[pre.scope()]
			h.mu.Unlock()
			recv(t, e.done)
			if got := h.Do(ctx, Request{Op: "sessions"}); len(got.Sessions) != 0 {
				t.Fatal(got)
			}
			before := time.Now()
			r := h.Do(ctx, connect)
			if r.Code != code || calls.Load() != 1 {
				t.Fatal(r, calls.Load())
			}
			if code == "" && (r.Status != "connected" || r.AuthorizedAt.After(before)) {
				t.Fatal(r)
			}
			if code != "" && len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 0 {
				t.Fatal("denial authorized session")
			}
		})
	}
}

func TestEarlyDecisionBoundToInput(t *testing.T) {
	for _, field := range []string{"project", "turn", "text", "repeat", "instance", "message", "digest"} {
		t.Run(field, func(t *testing.T) {
			host := "codex"
			if field == "instance" || field == "message" || field == "digest" {
				host = "deepseek"
			}
			h, s, pre, connect := earlyFixture(t, host)
			var calls atomic.Int32
			h.approve = func(context.Context, string, string) *Result {
				if calls.Add(1) == 1 {
					return nil
				}
				return Error("CONNECT_DENIED")
			}
			ctx := context.Background()
			h.Do(ctx, pre)
			waitFor(t, func() bool { return calls.Load() == 1 })
			switch field {
			case "project":
				s.snap.Project = "/elsewhere"
			case "turn":
				s.snap.Turn = "other"
			case "text", "digest":
				s.snap.Inputs[0].Text = "changed"
			case "repeat":
				s.snap.Inputs = append(s.snap.Inputs, s.snap.Inputs[0])
			case "instance":
				s.snap.Instance = "other"
			case "message":
				s.snap.Inputs[0].ClientID = "local:other"
			}
			if r := h.Do(ctx, connect); r.Code != "CONNECT_DENIED" || calls.Load() != 2 {
				t.Fatal(r)
			}
		})
	}
}

func TestDisconnectEarly(t *testing.T) {
	for _, all := range []bool{false, true} {
		h, _, pre, _ := earlyFixture(t, "codex")
		done := make(chan struct{})
		h.approve = func(ctx context.Context, _, _ string) *Result { <-ctx.Done(); close(done); return Error("INTERRUPTED") }
		r := Request{Op: "disconnect", All: all}
		if !all {
			r.Session = "s"
		}
		h.Do(context.Background(), pre)
		if result := h.Do(context.Background(), r); result.Status != "disconnected" {
			t.Fatal(result)
		}
		recv(t, done)
	}
}

func TestUnclaimedApprovalExpires(t *testing.T) {
	h, _, pre, _ := earlyFixture(t, "codex")
	h.AuthorizationTTL = 20 * time.Millisecond
	if r := h.Do(context.Background(), pre); r.Status != "pending" {
		t.Fatal(r)
	}
	waitFor(t, func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.early) == 0 })
	if r := h.Do(context.Background(), Request{Op: "sessions"}); len(r.Sessions) != 0 {
		t.Fatal(r)
	}
}

func TestEarlyChangedWhilePrompting(t *testing.T) {
	h, s, pre, connect := earlyFixture(t, "codex")
	release := make(chan struct{})
	h.approve = func(ctx context.Context, _, _ string) *Result {
		select {
		case <-ctx.Done():
			return Error("INTERRUPTED")
		case <-release:
			return nil
		}
	}
	ctx := context.Background()
	h.Do(ctx, pre)
	result := make(chan *Result, 1)
	go func() { result <- h.Do(ctx, connect) }()
	waitFor(t, func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.early) == 0 })
	s.mu.Lock()
	s.snap.Inputs = []agent.Input{{Text: "new local input"}}
	s.mu.Unlock()
	close(release)
	if r := recv(t, result); r.Code != "SESSION_CHANGED" {
		t.Fatal(r)
	}
	if len(h.Do(ctx, Request{Op: "sessions"}).Sessions) != 0 {
		t.Fatal("granted despite input change")
	}
}
