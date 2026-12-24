package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	t.Setenv("MAZAI_SESSION", "shared")
	t.Setenv("CODEX_THREAD_ID", "one")
	r, err := parse([]string{"ask", "--wait", "0", "--stdin"}, strings.NewReader("please\ncontinue"))
	if err != nil || r.Wait != 0 || r.Timeout != 0 || r.Text != "please\ncontinue" || r.Session != "one" {
		t.Fatal(r, err)
	}
	for _, args := range [][]string{{"cancel", "a", "b"}, {"send", "x"}, {"ask", "--wait", "-2m", "hi"}, {"wait"}, {"ask", "--timeout", "0", "hi"}, {"ask", "--stdin", "hi"}} {
		if _, err := parse(args, strings.NewReader("")); err == nil {
			t.Fatal(args)
		}
	}
}

func TestHookSession(t *testing.T) {
	for _, k := range []string{"Interrupt", "UserPromptSubmit"} {
		if hookSession(strings.NewReader(`{"hook_event_name":"`+k+`","session_id":"agent-01","prompt":"not forwarded"}`)) != "agent-01" {
			t.Fatal(k)
		}
	}
	if hookSession(strings.NewReader(`{"hook_event_name":"Stop","session_id":"x"}`)) != "" {
		t.Fatal("unrelated hook")
	}
}

func TestOptionalConfig(t *testing.T) {
	dir := t.TempDir()
	cfg, d, err := readConfig(dir, "")
	if err != nil || cfg.Default != "" || d != 24*time.Hour {
		t.Fatal(cfg, d, err)
	}
	path := filepath.Join(dir, "config.json")
	if _, _, err := readConfig(dir, path); err == nil {
		t.Fatal("missing explicit config")
	}
	for _, raw := range []string{`{"timeout":"25h"}`, `{"feishu":{"owner":"ou_old"}}`, `{"secret":"forbidden"}`, `null`, `{"timeout":"0s"}`} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := readConfig(dir, ""); err == nil {
			t.Fatal(raw)
		}
	}
	if err := os.WriteFile(path, []byte(`{"default_channel":"feishu","timeout":"3h"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, d, err = readConfig(dir, "")
	if err != nil || cfg.Default != "feishu" || d != 3*time.Hour {
		t.Fatal(cfg, d, err)
	}
}

func TestWaitDefaultAndSegments(t *testing.T) {
	for _, args := range [][]string{{"ask", "hi"}, {"wait", "req_123"}} {
		r, err := parse(args, strings.NewReader(""))
		if err != nil || r.Wait != 24*time.Hour {
			t.Fatal(r, err)
		}
		r, err = parse([]string{args[0], "--wait", "2s", args[1]}, strings.NewReader(""))
		if err != nil || r.Wait != 2*time.Second {
			t.Fatal(r, err)
		}
	}
}

func TestAutomaticAgent(t *testing.T) {
	t.Setenv("MAZAI_SESSION", "shared")
	t.Setenv("CODEX_THREAD_ID", "")
	r, err := parse([]string{"ask", "hi"}, strings.NewReader(""))
	if err != nil || r.Agent != "unknown" || r.Session != "default" {
		t.Fatal(r, err)
	}
	t.Setenv("CODEX_THREAD_ID", "stable")
	r, err = parse([]string{"ask", "--agent", "Cursor", "hi"}, strings.NewReader(""))
	if err != nil || r.Agent != "cursor" || r.Session != "default" {
		t.Fatal(r, err)
	}
	if _, err = parse([]string{"send", "--agent", "a\nb", "--to", "me", "hi"}, strings.NewReader("")); err == nil {
		t.Fatal("log injection")
	}
}

func TestAskRejectsRecipientOptions(t *testing.T) {
	for _, flags := range [][]string{
		{"--to", "Sam"}, {"--to=other@example.com"}, {"--department", "sales"},
		{"--to", "me"}, {"--to="}, {"--department="}, {"--to", "Sam", "--to="},
	} {
		args := append([]string{"ask", "--agent", "codex", "--stdin"}, flags...)
		input := strings.NewReader("private question")
		_, err := parse(args, input)
		if err == nil || !strings.Contains(err.Error(), "ASK_SELF_ONLY") || input.Len() != len("private question") {
			t.Fatalf("flags %q: err=%v, unread=%d", flags, err, input.Len())
		}
	}
}

func TestParseAuthorize(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "review")
	r, err := parse([]string{"authorize", "--agent", "codex", "--via", "feishu"}, nil)
	if err != nil || r.Session != "review" || r.Via != "feishu" || r.Text != "" {
		t.Fatal(r, err)
	}
	for _, args := range [][]string{{"revoke", "--grant="}, {"authorize", "text"}, {"authorize", "--to", "me"}, {"authorize", "--stdin"}, {"send", "--grant", "grant_x", "--to", "me", "hi"}} {
		if _, err := parse(args, nil); err == nil {
			t.Fatal(args)
		}
	}
	for _, args := range [][]string{{"ask", "--agent", "cursor", "--grant", "grant_x", "done"}, {"revoke", "--agent", "cursor", "--grant", "grant_x"}} {
		if r, err := parse(args, nil); err != nil || r.Grant != "grant_x" || r.Session != "default" {
			t.Fatal(r, err)
		}
	}
}
