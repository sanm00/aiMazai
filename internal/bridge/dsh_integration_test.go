package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"mazai/internal/agent/dsh"
)

func TestNativeDSH(t *testing.T) {
	const binary = "/Applications/DeepSeek Harness.app/Contents/MacOS/DeepSeek Harness"
	if _, e := os.Stat(binary); os.IsNotExist(e) {
		t.Skip("DSH Desktop unavailable")
	}
	tmp, e := os.MkdirTemp("/tmp", "mazai-")
	if e != nil {
		t.Fatal(e)
	}
	defer os.RemoveAll(tmp)
	t.Setenv("HOME", tmp)
	profile := tmp + "/.dsh/profiles/desktop"
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(profile, 0700))
	root, e := filepath.Abs("../..")
	must(e)
	must(os.WriteFile(profile+"/package.json", []byte(`{"name":"temporary-probe","private":true,"dsh":{"profile":{"bundles":[]}}}`), 0600))
	must(os.MkdirAll(tmp+"/.local/bin", 0700))
	must(os.WriteFile(tmp+"/.local/bin/mazai", []byte(`#!/bin/sh
test "$1 $2" = "_prompt deepseek" || exit 1
cat > "$HOME/event.tmp"
mv "$HOME/event.tmp" "$HOME/event"
`), 0700))
	installer := exec.Command("sh", root+"/scripts/install-dsh.sh")
	installer.Env = []string{"HOME=" + tmp, "DSH_HOME=" + tmp + "/.dsh", "PATH=" + tmp + "/.local/bin:" + os.Getenv("PATH")}
	if out, err := installer.CombinedOutput(); err != nil {
		t.Fatalf("Install local DSH archive: %v\n%s", err, out)
	}
	ds := new(dsh.Adapter)
	sock := tmp + "/.mazai/bridge.sock"
	ln, e := net.Listen("unix", sock)
	must(e)
	defer ln.Close()
	must(os.Chmod(sock, 0600))
	srv := &http.Server{Handler: http.HandlerFunc(ds.Verify)}
	go srv.Serve(ln)
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--expose-internals", root+"/tests/dsh-runtime.mjs")
	cmd.Dir = tmp
	cmd.Env = []string{"HOME=" + tmp, "DSH_HOME=" + tmp + "/.dsh", "PATH=/usr/bin:/bin", "ELECTRON_RUN_AS_NODE=1"}
	in, e := cmd.StdinPipe()
	must(e)
	stdout, e := cmd.StdoutPipe()
	must(e)
	cmd.Stderr = os.Stderr
	scan := bufio.NewScanner(stdout)
	must(cmd.Start())
	defer func() {
		fmt.Fprintln(in, "end")
		in.Close()
		if err := cmd.Wait(); err != nil {
			t.Error(err)
		}
	}()
	if !scan.Scan() || scan.Text() != "READY" {
		t.Fatal(scan.Text())
	}
	if !dsh.Probe() {
		t.Fatal("plugin unavailable")
	}
	if _, e := ds.Open(ctx, "missing"); e == nil {
		t.Fatal("accepted missing session")
	}
	const id = "only-fixture"
	observer, e := ds.Open(ctx, id)
	must(e)
	defer observer.Close()
	control := func(op string) {
		t.Helper()
		if _, err := fmt.Fprintln(in, op); err != nil || !scan.Scan() || scan.Text() != "ok" {
			t.Fatal(op, err)
		}
	}

	var event struct {
		Session                                string `json:"session_id"`
		Cwd, Message, Instance, Digest, Prompt string
	}
	waitFor(t, func() bool {
		data, err := os.ReadFile(tmp + "/event")
		return err == nil && json.Unmarshal(data, &event) == nil
	})
	if event.Session != id || event.Prompt != "马仔接管" {
		t.Fatal(event)
	}
	observed, err := ds.Open(ctx, event.Session)
	must(err)
	snap, err := observed.Read(ctx)
	observed.Close()
	must(err)
	p := Prompt{Project: event.Cwd, Message: event.Message, Instance: event.Instance, Digest: event.Digest}
	if !p.valid("deepseek") || !p.matches(snap) {
		t.Fatal(p, snap)
	}
	h, out := hub(t, nil)
	defer h.Close()
	h.Agents["deepseek"] = ds
	prompts := 0
	h.approve = func(context.Context, string, string) *Result { prompts++; return nil }
	req := Request{Agent: "deepseek", Op: "connect", Session: id}
	pre := Request{Agent: "deepseek", Op: "prepare", Session: id, Early: &p}
	if got := h.Do(ctx, pre); got.Status != "pending" {
		t.Fatal(got)
	}
	first := h.Do(ctx, req)
	if first.Status != "connected" || prompts != 1 {
		t.Fatalf("connect result %+v, approval count %d", first, prompts)
	}
	t.Log("native prepare and connect shared one approval")
	// A direct self-send from a second active session must suppress the
	// local delivery confirmation and preserve the correct reply target.
	other := Request{Agent: "deepseek", Session: "other-fixture", Op: "send", To: "me", Text: "**original**"}
	if sent := h.Do(ctx, other); sent.Status != "sent" || sent.Authorized == nil || !*sent.Authorized {
		t.Fatal(sent)
	}
	control("connected")
	early := notified(t, h, out, other.Text)
	early.Text = "reply"
	h.Receive(early)
	reply := notified(t, h, out, "**answer** private|reply")
	reply.Text = "结束"
	h.Receive(reply)
	control("answer")
	a := notified(t, h, out, "**answer** 马仔接管")
	t.Log("first notification ok")
	a.Text = "B"
	h.Receive(a)
	h.Receive(a)
	b := notified(t, h, out, "**answer** 马仔接管|B")
	a.ID = NewID()
	a.Text = "stale"
	h.Receive(a)
	b.Text = "C"
	h.Receive(b)
	notified(t, h, out, "**answer** 马仔接管|B|C")
	if prompts != 2 {
		t.Fatal(prompts)
	}
	t.Log("two quotes on original session, duplicate and stale replies ignored, approval count", prompts)
	control("local")
	waitFor(t, func() bool { r, _ := observer.Read(ctx); return r.Turn == "4" && r.Status == "inProgress" })
	waitFor(t, func() bool { r, _ := observer.Read(ctx); return r.Status == "completed" })
	check := req
	check.Op = "status"
	st := h.Do(ctx, check)
	if *st.Authorized || !st.SessionAuthorized || len(out) != 0 {
		t.Fatal(st, len(out))
	}
	t.Log("local takeover private")
	control("local")
	waitFor(t, func() bool { r, _ := observer.Read(ctx); return r.Turn == "5" && r.Status == "inProgress" })
	again := h.Do(ctx, req)
	if !again.Reused || prompts != 2 || again.Ref != first.Ref || again.ExpiresAt != first.ExpiresAt {
		t.Fatal(again)
	}
	last := notified(t, h, out, "**answer** 马仔接管|B|C|local|local")
	last.Text = "continue"
	h.Receive(last)
	waitFor(t, func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		c := h.connections[req.scope()]
		return c != nil && c.current.Turn == "6" && c.State == "running"
	})
	if got := h.Do(ctx, req); got.Code != "ALREADY_CONNECTED" {
		t.Fatal("duplicate connect replaced remote turn", got)
	}
	last.ID = NewID()
	last.Text = "/stop"
	h.Receive(last)
	if h.Do(ctx, check).SessionAuthorized {
		t.Fatal("stop failed")
	}
	waitFor(t, func() bool { r, _ := observer.Read(ctx); return r.Turn == "6" && r.Status == "completed" })
	if len(out) != 0 {
		t.Fatal("notified after /stop")
	}
	control("dispose")
	if _, e := observer.Read(ctx); e == nil {
		t.Fatal("still bound")
	}
	t.Log("grant reuse, /stop and closed-session refusal ok")
}
