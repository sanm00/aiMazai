package cli

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mazai/internal/bridge"
	"mazai/internal/settings"
)

func parse(args []string, input io.Reader) (bridge.Request, error) {
	var c command
	err := c.parse(args, input)
	return c.Request, err
}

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
	cfg, d, err := settings.Read(dir, "")
	if err != nil || cfg.Default != "" || d != 24*time.Hour {
		t.Fatal(cfg, d, err)
	}
	path := filepath.Join(dir, "config.json")
	if _, _, err := settings.Read(dir, path); err == nil {
		t.Fatal("missing explicit config")
	}
	for _, raw := range []string{`{"timeout":"25h"}`, `{"feishu":{"owner":"ou_old"}}`, `{"secret":"forbidden"}`, `null`, `{"timeout":"0s"}`} {
		if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := settings.Read(dir, ""); err == nil {
			t.Fatal(raw)
		}
	}
	if err := os.WriteFile(path, []byte(`{"default_channel":"feishu","timeout":"3h"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, d, err = settings.Read(dir, "")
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
	for _, args := range [][]string{{"revoke", "--grant="}, {"ask", "--session", "named", "--grant", "grant_x", "done"}, {"wait", "--grant", "grant_x", "req_x"}, {"authorize", "text"}, {"authorize", "--to", "me"}, {"authorize", "--stdin"}, {"send", "--grant", "grant_x", "--to", "me", "hi"}} {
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

func TestTTLConfig(t *testing.T) {
	dir := t.TempDir()
	cfg, _, err := settings.Read(dir, "")
	if err != nil || cfg.TTL != 24*time.Hour {
		t.Fatal(cfg, err)
	}
	for _, v := range []string{`null`, `0`, `""`, `"0s"`, `"-2h"`, `"forever"`, `"90m"`} {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"authorization_ttl":`+v+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, timeout, err := settings.Read(dir, "")
		if v == `"90m"` {
			if err != nil || cfg.TTL != 90*time.Minute || timeout != 24*time.Hour {
				t.Fatal(cfg, err)
			}
		} else if err == nil {
			t.Fatal(v)
		}
	}
}

func TestAuthorizationFlags(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "one")
	if r, err := parse([]string{"authorize", "--renew"}, nil); err != nil || !r.Renew || r.Session != "one" {
		t.Fatal(r, err)
	}
	if r, err := parse([]string{"revoke", "--all"}, nil); err != nil || !r.All || r.Session != "default" {
		t.Fatal(r, err)
	}
	for _, args := range [][]string{{"revoke", "--all", "--session", "one"}, {"revoke", "--all", "--grant", "a"}, {"ask", "--renew", "q"}} {
		if _, err := parse(args, nil); err == nil {
			t.Fatal(args)
		}
	}
}

func TestCommandScopes(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "test")
	for _, op := range []string{"auth", "authorize"} {
		var c command
		if err := c.parse([]string{op, "--json", "--agent", "codex", "--via", "feishu"}, nil); err != nil || !c.machine || c.Op != "authorize" || c.Session != "test" || c.Via != "feishu" {
			t.Fatal(c, err)
		}
	}
	for _, args := range [][]string{
		{"revoke", "--ref", "abcdef", "--session", "one"}, {"revoke", "--ref", "abcdef", "--all"}, {"revoke", "--ref="},
		{"stop", "--session", "one"}, {"channels", "use", "feishu"}, {"channels", "set-default"}, {"channels", "remove", "one", "two"},
		{"send", "--session", "x", "--to", "me", "test"}, {"logs", "--agent", "bad input"}, {"auth", "--via="},
	} {
		if _, err := parse(args, nil); err == nil {
			t.Fatal(args)
		}
	}
}
