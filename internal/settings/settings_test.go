package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const bindingJSON = `{"profile":"test","app_id":"cli_app","owner":"ou_owner"}`

func TestMigrateOnSave(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "feishu-binding.json")
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(old, []byte(bindingJSON), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"timeout":"1h","authorization_ttl":"8h"}`), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, timeout, err := Read(dir, "")
	if err != nil || !cfg.legacy || cfg.Channels["feishu"].Owner != "ou_owner" || cfg.TTL != 8*time.Hour || timeout != time.Hour {
		t.Fatal(cfg, err)
	}
	if _, err := os.Stat(old); err != nil {
		t.Fatal("read changed legacy file", err)
	}
	if err := cfg.Save(dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(old + ".bak"); err != nil || string(b) != bindingJSON {
		t.Fatal(err)
	}
	current, _, err := Read(dir, "")
	if err != nil || current.legacy || current.Default != "feishu" || current.TTL != cfg.TTL || current.Timeout != cfg.Timeout || current.Channels["feishu"] != cfg.Channels["feishu"] {
		t.Fatal(current, err)
	}
	if err := os.Rename(old+".bak", old); err != nil {
		t.Fatal(err)
	}
	delete(current.Channels, "feishu")
	if err := current.Save(dir); err != nil {
		t.Fatal(err)
	}
	if c, _, err := Read(dir, ""); err != nil || len(c.Channels) > 0 {
		t.Fatal("removed binding returned", err)
	}
}

func TestBindingBoundaries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	for _, body := range []string{`{"channels":null}`, `{"channels":{"feishu":{"token":"no"}}}`, `{"timeout":null}`} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Read(dir, ""); err == nil {
			t.Fatal(body)
		}
	}
	body := []byte(`{"channels":{"feishu":` + bindingJSON + `}}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Read(t.TempDir(), path); err == nil {
		t.Fatal("custom binding accepted")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Read(dir, ""); err == nil {
		t.Fatal("public binding accepted")
	}
}
