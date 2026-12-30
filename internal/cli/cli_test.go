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

func TestCommands(t *testing.T) {
	t.Setenv("DSH_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "existing")
	r, err := parse([]string{"connect", "--json"}, nil)
	if err != nil || r.Session != "existing" || r.Agent != "codex" {
		t.Fatal(r, err)
	}
	for _, args := range [][]string{{"ask"}, {"wait"}, {"cancel"}, {"auth"}, {"authorize"}, {"revoke"}, {"connect", "--to", "me"}, {"connect", "--group", "x"}, {"disconnect", "--ref", "a", "--all"}, {"send", "--to", "me", "--wait", "0"}, {"send", "--to", "me", "--group", "g", "hi"}, {"status", "req_old"}} {
		if _, err := parse(args, nil); err == nil {
			t.Fatal(args)
		}
	}
	r, err = parse([]string{"send", "--agent", "other", "--to", "me", "--stdin"}, strings.NewReader("hello"))
	if err != nil || r.Agent != "other" || r.Session != "default" || r.Text != "hello" {
		t.Fatal(r, err)
	}
}
func TestTTLConfig(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"90m", "-2s", "0", "invalid"} {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"authorization_ttl":"`+v+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := settings.Read(dir, "")
		if (err == nil) != (v == "90m") || err == nil && cfg.TTL != 90*time.Minute {
			t.Fatal(v, cfg, err)
		}
	}
}

func TestReplyableSelfSend(t *testing.T) {
	t.Setenv("DSH_SESSION_ID", "")
	t.Setenv("CODEX_THREAD_ID", "active")
	const original = "  完整原文\n\n正文\r\n"
	r, err := parse([]string{"send", "--to", "me", "--stdin"}, strings.NewReader(original))
	if err != nil || r.Session != "active" || r.Agent != "codex" || r.OneWay || r.Text != original {
		t.Fatal(r, err)
	}
	r, err = parse([]string{"send", "--to", "me", "--one-way", "--stdin"}, strings.NewReader(original))
	if err != nil || !r.OneWay || r.Session != "default" || r.Text != original {
		t.Fatal(r, err)
	}
	for _, args := range [][]string{{"send", "--group", "g", "--one-way", "text"}, {"send", "--session", "another", "--to", "me", "hi"}, {"connect", "--one-way"}} {
		if _, err := parse(args, nil); err == nil {
			t.Fatal(args)
		}
	}
}

func TestDSHHostSelection(t *testing.T) {
	t.Setenv("CODEX_THREAD_ID", "")
	t.Setenv("DSH_SESSION_ID", "local.session-1")
	for _, args := range [][]string{{"connect"}, {"connect", "--agent", "deepseek"}, {"connect", "--agent", "dsh"}, {"status"}, {"disconnect"}, {"send", "--to", "me", "body"}} {
		r, err := parse(args, nil)
		if err != nil || r.Agent != "deepseek" || r.Session != "local.session-1" {
			t.Fatal(args, r, err)
		}
	}
	if _, err := parse([]string{"connect", "--session", "another"}, nil); err == nil {
		t.Fatal("accepted another session")
	}
	r, err := parse([]string{"send", "--to", "me", "--one-way", "body"}, nil)
	if err != nil || r.Session != "default" {
		t.Fatal(r, err)
	}
	t.Setenv("CODEX_THREAD_ID", "inherited")
	if _, err := parse([]string{"connect", "--agent", "deepseek"}, nil); err == nil {
		t.Fatal("ambiguous host")
	}
	if host, _ := currentHost(); host != "unknown" {
		t.Fatal(host)
	}
}

func TestGroupMentions(t *testing.T) {
	args := []string{"send", "--group", "Team", "--at", " 张三 ", "--at", "Li Si", "--stdin"}
	r, err := parse(args, strings.NewReader(strings.Repeat("x", bridge.TextLimit)))
	if err != nil || r.MayConnect() || strings.Join(r.Mentions, ",") != "张三,Li Si" || r.File != nil {
		t.Fatal(r.Mentions, err)
	}
	for _, args := range [][]string{
		args,
		{"send", "--to", "me", "--at", "张三", "hi"},
		{"send", "--group", "Team", "--at", " ", "hi"},
		{"send", "--group", "Team", "--at", "all", "hi"},
		{"send", "--group", "Team", "--at", "所有人", "hi"},
		{"send", "--group", "Team", "--at", "张三", "--file", "x"},
	} {
		_, err := parse(args, strings.NewReader(strings.Repeat("x", bridge.TextLimit+1)))
		if e, ok := err.(commandError); !ok || e.code != "INVALID_MENTION" {
			t.Fatal(args, err)
		}
	}
}
