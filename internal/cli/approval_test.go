package cli

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"mazai/internal/agent"
	"mazai/internal/bridge"
	"mazai/internal/feishu"
)

func TestDialogSyntax(t *testing.T) {
	if _, err := os.Stat("/usr/bin/osacompile"); err != nil {
		t.Skip("macOS only")
	}
	if out, err := exec.Command("/usr/bin/osacompile", "-o", filepath.Join(t.TempDir(), "dialog.scpt"), "dialog.applescript").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

type mockAgent struct {
	reads   atomic.Int32
	done    atomic.Bool
	replies chan agent.Input
}

func (a *mockAgent) Open(context.Context, string) (agent.Session, error) { return a, nil }
func (a *mockAgent) Read(context.Context) (agent.Snapshot, error) {
	a.reads.Add(1)
	if a.done.Load() {
		return agent.Snapshot{Project: "review", Turn: "same", Status: "completed", Final: "local confirmation"}, nil
	}
	return agent.Snapshot{Project: "review", Turn: "same", Status: "inProgress"}, nil
}
func (a *mockAgent) Submit(_ context.Context, in agent.Input) (string, error) {
	a.replies <- in
	return "queue", nil
}
func (a *mockAgent) Withdraw(context.Context, agent.Submission) error { return nil }
func (a *mockAgent) Close()                                           {}

func TestLocalConsentBeforeSubscription(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dir := t.TempDir()
	fixture, err := os.ReadFile("../../tests/fixtures/lark-cli.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lark-cli"), fixture, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	ch, err := feishu.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	allow := false
	h := newHub(ctx, ch, ch.Owner(), false, func(_ context.Context, session, project string) *bridge.Result {
		if session != "codex/one" || project != "review" {
			t.Fatal(session, project)
		}
		if !allow {
			return bridge.Error("CONNECT_DENIED")
		}
		return nil
	}, make(chan error, 1))
	defer h.Close()
	host := &mockAgent{replies: make(chan agent.Input, 1)}
	h.Agents = map[string]agent.Adapter{"codex": host}
	assertNoSend := func() {
		t.Helper()
		for _, file := range []string{"sends", "posts"} {
			if _, err := os.Stat(filepath.Join(dir, file)); !os.IsNotExist(err) {
				t.Fatalf("unexpected %s", file)
			}
		}
	}
	r := bridge.Request{Op: "connect", Agent: "codex", Session: "one"}
	if h.Do(ctx, r).Code != "CONNECT_DENIED" || h.Listening.Load() {
		t.Fatal("pre-approval subscription")
	}
	allow = true
	if result := h.Do(ctx, r); result.Status != "connected" || !h.Listening.Load() {
		t.Fatal(result)
	}
	assertNoSend()
	h.Do(ctx, bridge.Request{Op: "disconnect", All: true})
	// Exercise CLI parsing, owner lookup, approval and payload encoding together.
	t.Setenv("DSH_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "one")
	const original = "  评审结论 **完整**\r\n\n<code> & 结尾  \n"
	req, err := parse([]string{"send", "--to", "OWNER@example.com", "--stdin"}, strings.NewReader(original))
	if err != nil {
		t.Fatal(err)
	}
	allow = false
	if got := h.Do(ctx, req); got.Code != "CONNECT_DENIED" {
		t.Fatal(got)
	}
	assertNoSend()
	allow = true
	if got := h.Do(ctx, req); got.Status != "sent" || got.Delivery != "confirmed" || got.Authorized == nil || !*got.Authorized {
		t.Fatal(got)
	}
	data, err := os.ReadFile(filepath.Join(dir, "post-body"))
	var sent struct {
		Locale struct {
			Content [][]struct{ Tag, Text string }
		} `json:"zh_cn"`
	}
	if err != nil || json.Unmarshal(data, &sent) != nil || len(sent.Locale.Content) != 1 || len(sent.Locale.Content[0]) != 1 ||
		sent.Locale.Content[0][0].Tag != "md" || sent.Locale.Content[0][0].Text != original {
		t.Fatal("changed body", err)
	}
	host.done.Store(true)
	reply := bridge.Event{ID: "om_reply", Chat: "oc_chat", Sender: ch.Owner(), Parent: "om_post", Text: "继续"}
	h.Receive(reply)
	select {
	case in := <-host.replies:
		if in.Text != reply.Text || in.ClientID == "" {
			t.Fatal(in)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("quoted post did not reach the original session")
	}
	lines, err := os.ReadFile(filepath.Join(dir, "posts"))
	if err != nil || string(lines) != "ou_owner bot\n" {
		t.Fatal("wrong message count", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "sends")); !os.IsNotExist(err) {
		t.Fatal("unexpected text resend")
	}
}

func TestStatusAndDisconnectBySession(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")
	ctx := context.Background()
	h := bridge.New(bridge.Demo{}, "owner", true, func(context.Context, string, string) *bridge.Result { return nil })
	defer h.Close()
	h.Agents = map[string]agent.Adapter{"codex": &mockAgent{}, "other": &mockAgent{}}
	run := func(args ...string) *bridge.Result {
		t.Helper()
		req, err := parse(args, nil)
		if err != nil {
			t.Fatal(err)
		}
		return h.Do(ctx, req)
	}
	for _, name := range []string{"codex", "other"} {
		if r := run("connect", "--session", "one", "--agent", name); r.Status != "connected" {
			t.Fatal(r)
		}
	}
	check := func(code string, n int, args ...string) {
		t.Helper()
		r := run(append([]string{"disconnect", "--session", "one"}, args...)...)
		remaining := len(run("sessions").Sessions)
		if r.Code != code || code == "" && r.Status != "disconnected" || remaining != n {
			t.Fatalf("%v: result %+v, remaining %d", args, r, remaining)
		}
	}
	for _, env := range []string{"other-thread", ""} {
		t.Setenv("CODEX_THREAD_ID", env)
		if r := run("status", "--session", "one"); r.Code != "AMBIGUOUS_SESSION" {
			t.Errorf("ambiguous status with env %q: %+v", env, r)
		}
		check("AMBIGUOUS_SESSION", 2)
	}
	explicit := run("status", "--session", "one", "--agent", "codex")
	if explicit.Authorized == nil || !*explicit.Authorized || explicit.Ref == "" {
		t.Fatal(explicit)
	}
	check("UNKNOWN_SESSION", 2, "--agent", "wrong")
	check("", 1, "--agent", "other")
	r := run("status", "--session", "one")
	if r.Authorized == nil || !*r.Authorized || r.Agent != "codex" || r.Ref != explicit.Ref || r.Lifetime == nil {
		t.Errorf("unique status: %+v", r)
	}
	check("", 0)
	if r := run("status", "--session", "one"); r.Authorized == nil || *r.Authorized || r.Ref != "" {
		t.Fatal(r)
	}
	check("UNKNOWN_SESSION", 0)
}
