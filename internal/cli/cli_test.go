package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	t.Setenv("MAZAI_SESSION", "one")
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
