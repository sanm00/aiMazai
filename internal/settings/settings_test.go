package settings

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

const bindingJSON = `{"profile":"test","app_id":"cli_app","owner":"ou_owner"}`

func TestOnlyConfigJSONSuppliesBindings(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "feishu-binding.json")
	if err := os.WriteFile(old, []byte(bindingJSON), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Read(dir, "")
	if err != nil || len(cfg.Channels) != 0 || cfg.TTL != 24*time.Hour || cfg.Idle != 30*time.Minute {
		t.Fatal(cfg, err)
	}
	if err := cfg.Save(dir); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(old); err != nil || string(b) != bindingJSON {
		t.Fatal("unrelated file modified", err)
	}
	if _, err := os.Stat(old + ".bak"); !os.IsNotExist(err) {
		t.Fatal("unexpected backup", err)
	}
}

func TestBindingBoundaries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	for _, body := range []string{`{"channels":null}`, `{"channels":{"feishu":{"token":"no"}}}`, `{"timeout":"1h"}`, `{"idle_timeout":null}`} {
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := Read(dir, ""); err == nil {
			t.Fatal(body)
		}
	}
	body := []byte(`{"channels":{"feishu":` + bindingJSON + `}}`)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(t.TempDir(), path); err == nil {
		t.Fatal("custom binding accepted")
	}
	if err := os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(dir, ""); err == nil {
		t.Fatal("public binding accepted")
	}
}

func TestIdleTimeout(t *testing.T) {
	dir := t.TempDir()
	for _, v := range []string{"", "0s", "-1m", "soon", "15m"} {
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"idle_timeout":"`+v+`"}`), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Read(dir, "")
		if (err == nil) != (v == "15m") || err == nil && cfg.Idle != 15*time.Minute {
			t.Fatalf("%q: %v, %v", v, cfg.Idle, err)
		}
	}
}
