package cli

import (
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
)

func TestInitAndHostSelection(t *testing.T) {
	t.Setenv("DSH_SESSION_ID", "active")
	for _, args := range [][]string{{"init"}, {"init", "--json"}, {"channels"}, {"agents"}} {
		var c command
		if e := c.parse(args, nil); e != nil || len(c.hosts) != 0 || c.Agent != "" || c.Via != "" {
			t.Fatal(args, e, c)
		}
	}
	for _, args := range [][]string{
		{"init", "--feishu"}, {"init", "--via", "feishu"}, {"init", "--agent", "dsh"},
		{"install", "codex"}, {"agents", "init"}, {"agents", "codex"}, {"agents", "init", "codex", "other"},
		{"channels", "add", "feishu"}, {"channels", "init"}, {"channels", "init", "feishu", "dsh"},
		{"doctor", "--agent", "dsh"},
	} {
		var c command
		if e := c.parse(args, nil); e == nil {
			t.Fatal(args)
		}
	}
	var channel command
	if e := channel.parse([]string{"channels", "init", "feishu", "--json"}, nil); e != nil || channel.action != "init" || channel.Via != "feishu" || !channel.machine {
		t.Fatal(e, channel)
	}
	var c command
	if e := c.parse([]string{"agents", "init", "codex", "dsh", "deepseek", "--json"}, nil); e != nil || len(c.hosts) != 2 || !c.hosts["deepseek"] || !c.hosts["codex"] || !c.machine {
		t.Fatal(e, c)
	}
}

func TestSkillInstallPreservesEdits(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	data := fstest.MapFS{
		"skills/mazai/assets/icon.svg":    &fstest.MapFile{Data: []byte("<svg/>")},
		"skills/mazai/SKILL.md":           &fstest.MapFile{Data: []byte("skill")},
		"skills/mazai/agents/openai.yaml": &fstest.MapFile{Data: []byte("yaml")},
	}
	if path, e := installSkill(data, home, dir); e != nil || path != "" {
		t.Fatal(path, e)
	}
	path := filepath.Join(home, ".agents", "skills", "mazai", "SKILL.md")
	if e := os.WriteFile(path, []byte("private edits"), 0600); e != nil {
		t.Fatal(e)
	}
	backup, e := installSkill(data, home, dir)
	if e != nil || backup == "" {
		t.Fatal(backup, e)
	}
	if b, e := os.ReadFile(filepath.Join(backup, "SKILL.md")); e != nil || string(b) != "private edits" {
		t.Fatal(e)
	}
	if b, e := installSkill(data, home, dir); e != nil || b != "" {
		t.Fatal(b, e)
	}
	if e := os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(filepath.Join(backup, "SKILL.md"), path); e != nil {
		t.Fatal(e)
	}
	if _, e := installSkill(data, home, dir); e == nil {
		t.Fatal("followed symlink")
	}
}
