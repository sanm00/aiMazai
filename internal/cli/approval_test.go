package cli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"mazai/internal/bridge"
	"mazai/internal/feishu"
)

// Exercise the real Feishu adapter through a fake executable, substituting
// only the dialog function. There is no approval bypass in the built CLI.
func TestEarlyAuthorization(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	dir := t.TempDir()
	fake, err := os.ReadFile("../../tests/fixtures/lark-cli.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "lark-cli"), fake, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	ch, err := feishu.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	prompt := func(_ context.Context, session, project string) *bridge.Result {
		if project != "review" || session == "" {
			t.Fatal("missing dialog identity")
		}
		n++
		if n == 1 {
			return bridge.Error("ASK_DENIED")
		}
		return nil
	}
	fatal := make(chan error, 1)
	h := newHub(ctx, ch, ch.Owner(), false, prompt, fatal)
	ask := bridge.Request{Op: "ask", Session: "trial", Project: "review", Text: "continue?", Timeout: time.Hour}
	check := func(s string, want bool) {
		r := h.Do(ctx, bridge.Request{Op: "status", Session: s})
		if r.Authorized == nil || *r.Authorized != want {
			t.Fatal("wrong grant", s, r)
		}
	}
	auth := bridge.Request{Op: "authorize", Session: "trial", Project: "review"}
	check("trial", false)
	if r := h.Do(ctx, auth); r.Code != "ASK_DENIED" {
		t.Fatal(r)
	}
	for _, path := range []string{"asked", "listener"} {
		if _, err := os.Stat(filepath.Join(dir, path)); !os.IsNotExist(err) {
			t.Fatal("side effect before approval", path)
		}
	}
	check("trial", false)
	for range 2 {
		if r := h.Do(ctx, auth); r.Status != "authorized" || r.Grant != "" || n != 2 {
			t.Fatal(r, n)
		}
	}
	check("trial", true)
	if st := h.Do(ctx, bridge.Request{Op: "status"}); !st.Listening || st.Channel != "feishu" {
		t.Fatal(st)
	}
	if _, err := os.Stat(filepath.Join(dir, "sends")); !os.IsNotExist(err) {
		t.Fatal("authorize sent a message")
	}
	r := h.Do(ctx, ask)
	if r.Status != "waiting" || n != 2 {
		t.Fatal(r, n)
	}
	check("trial", true)
	w := h.Do(ctx, bridge.Request{Op: "wait", Session: "trial", ID: r.ID, Wait: 2 * time.Second})
	if w.Status != "replied" || w.Content != "received" {
		t.Fatal(w)
	}
	if r := h.Do(ctx, ask); r.Status != "waiting" || n != 2 {
		t.Fatal("duplicate popup", r, n)
	}
	check("other", false)
	other := ask
	other.Session = "other"
	auth.Session = "other"
	if r := h.Do(ctx, auth); r.Status != "authorized" {
		t.Fatal(r)
	}
	if r := h.Do(ctx, other); r.Status != "waiting" || n != 3 {
		t.Fatal(r, n)
	}
	if r := h.Do(ctx, bridge.Request{Op: "revoke", Session: "trial"}); r.Status != "revoked" {
		t.Fatal(r)
	}
	check("other", true)
	check("trial", false)
	if r := h.Do(ctx, ask); r.Status != "sent" || !r.NotificationOnly || r.ID != "" || n != 3 {
		t.Fatal(r, n)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "listener")); err != nil || string(data) != "started\n" {
		t.Fatal("listener count", string(data), err)
	}
	select {
	case e := <-fatal:
		t.Fatal(e)
	default:
	}
}

type channelSpy struct {
	bridge.Demo
	sends atomic.Int32
}

func (s *channelSpy) Send(_ context.Context, t bridge.Target, text, key string) (bridge.Receipt, *bridge.Result) {
	s.sends.Add(1)
	return bridge.Receipt{ID: key, Chat: "demo"}, nil
}

func TestCancelPendingApproval(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ch := &channelSpy{}
	entered := make(chan struct{})
	prompt := func(ctx context.Context, session, project string) *bridge.Result {
		close(entered)
		<-ctx.Done()
		return nil // late GUI success must not grant
	}
	h := newHub(ctx, ch, "owner", false, prompt, make(chan error, 1))
	question := bridge.Request{Session: "test", Op: "authorize"}
	result := make(chan *bridge.Result, 1)
	go func() { result <- h.Do(ctx, question) }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("no prompt")
	}
	if r := h.Do(ctx, question); r.Code != "ASK_IN_PROGRESS" {
		t.Fatal(r)
	}
	if r := h.Do(ctx, bridge.Request{Op: "send", Session: "default", Text: "one", To: "me"}); r.Status != "sent" {
		t.Fatal(r)
	}
	h.Do(ctx, bridge.Request{Op: "cancel", Session: "test"})
	if r := <-result; r.Status != "cancelled" || ch.sends.Load() != 1 {
		t.Fatal(r)
	}
	if *h.Do(ctx, bridge.Request{Op: "status", Session: "test"}).Authorized {
		t.Fatal("late approval")
	}
}

func TestApprovalErrors(t *testing.T) {
	for _, code := range []string{"ASK_TIMEOUT", "ASK_PROMPT_UNAVAILABLE", "ASK_DENIED"} {
		ch := &channelSpy{}
		h := bridge.New(ch, "owner", false, func(context.Context, string, string) *bridge.Result { return bridge.Error(code) })
		r := h.Do(context.Background(), bridge.Request{Op: "authorize", Session: "test"})
		if r.Code != code || ch.sends.Load() != 0 {
			t.Fatal(r)
		}
	}
}

func TestDialogSyntax(t *testing.T) {
	if _, err := os.Stat("/usr/bin/osacompile"); err != nil {
		t.Skip("macOS only")
	}
	if out, err := exec.Command("/usr/bin/osacompile", "-o", filepath.Join(t.TempDir(), "dialog.scpt"), "dialog.applescript").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

type flakySubscriber struct {
	channelSpy
	attempts atomic.Int32
}

func (s *flakySubscriber) Listen(ctx context.Context, ready func(), receive func(bridge.Event)) error {
	if s.attempts.Add(1) == 1 {
		return errors.New("offline")
	}
	return s.Demo.Listen(ctx, ready, receive)
}

func TestSubscriptionFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	ch := &flakySubscriber{}
	prompts := 0
	prompt := func(context.Context, string, string) *bridge.Result {
		prompts++
		return nil
	}
	h := newHub(ctx, ch, "owner", false, prompt, make(chan error, 1))
	ask := bridge.Request{Op: "ask", Session: "a", Text: "test", Timeout: time.Minute}
	auth := bridge.Request{Op: "authorize", Session: "a"}
	if r := h.Do(ctx, auth); r.Code != "SUBSCRIPTION_FAILED" || ch.sends.Load() != 0 {
		t.Fatal(r)
	}
	if *h.Do(ctx, bridge.Request{Op: "status", Session: "a"}).Authorized {
		t.Fatal("failed subscription granted access")
	}
	if r := h.Do(ctx, bridge.Request{Op: "send", Session: "a", Text: "hi", To: "me"}); r.Status != "sent" {
		t.Fatal(r)
	}
	if r := h.Do(ctx, auth); r.Status != "authorized" {
		t.Fatal(r)
	}
	if r := h.Do(ctx, ask); r.Status != "waiting" || prompts != 2 || ch.sends.Load() != 2 {
		t.Fatal(r, prompts)
	}
}
