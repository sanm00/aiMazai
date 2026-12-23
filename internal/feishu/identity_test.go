package feishu

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mazai/internal/bridge"
)

func TestDiscoverAndBind(t *testing.T) {
	dir := t.TempDir()
	ctx := context.Background()
	err := os.WriteFile(filepath.Join(dir, "lark-cli"), []byte(`#!/bin/sh
set -eu
if [ "$1" != "whoami" ]; then echo unexpected > "$MARK"; exit 1; fi
app=cli_demo
if [ "$3" = bot ]; then app="${BOT_APP:-cli_demo}"; fi
printf '{"identity":"%s","profile":"sample","appId":"%s","available":true,"tokenStatus":"needs_refresh","onBehalfOf":{"openId":"%s","userName":"a name"},"private":"avoid-persisting"}' "$3" "$app" "$OWNER"
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("MARK", filepath.Join(dir, "unexpected"))
	t.Setenv("OWNER", "ou_user1")
	t.Setenv("BOT_APP", "cli_other")
	if _, err := Discover(ctx); err == nil {
		t.Fatal("mismatched bot app")
	}
	t.Setenv("BOT_APP", "cli_demo")
	c, err := Discover(ctx)
	if err != nil || c.Owner() != "ou_user1" {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "feishu-binding.json")
	no := func(string) bool { return false }
	yes := func(string) bool { return true }
	if c.Bind(ctx, dir, false, no) == nil {
		t.Fatal("declined")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("written without approval")
	}
	if err = c.Bind(ctx, dir, false, yes); err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(contents), "avoid-persisting") || strings.Contains(string(contents), "a name") {
		t.Fatal("unexpected storage")
	}
	if st, err := os.Stat(path); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("binding permissions")
	}
	if err = c.Bind(ctx, dir, false, no); err != nil {
		t.Fatal("unexpected second confirmation")
	}
	t.Setenv("OWNER", "ou_user2")
	if !errors.Is(c.Verify(ctx), ErrChanged) {
		t.Fatal("account drift")
	}
	if _, r := c.Send(ctx, bridge.Target{Name: "me"}, "x", "k"); r == nil || r.Code != "IDENTITY_UNVERIFIED" {
		t.Fatal("delivery allowed")
	}
	if _, err := os.Stat(os.Getenv("MARK")); !os.IsNotExist(err) {
		t.Fatal("unexpected send")
	}
	next, err := Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = next.Bind(ctx, dir, false, yes); !errors.Is(err, ErrChanged) {
		t.Fatal("silent rebind")
	}
	if err = next.Bind(ctx, dir, true, no); err == nil {
		t.Fatal("declined replacement")
	}
	if ok, _ := c.CheckBinding(dir); !ok {
		t.Fatal("lost existing binding")
	}
	if err = next.Bind(ctx, dir, true, yes); err != nil {
		t.Fatal(err)
	}
	if ok, _ := next.CheckBinding(dir); !ok {
		t.Fatal("explicit replacement failed")
	}
}
