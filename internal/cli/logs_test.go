package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mazai/internal/bridge"
)

type logSink chan string

func (s logSink) Write(p []byte) (int, error) {
	if len(p) > 0 {
		s <- string(p)
	}
	return len(p), nil
}

func TestFollowAndRotate(t *testing.T) {
	l, err := startLog(t.TempDir(), "live")
	if err != nil {
		t.Fatal(err)
	}
	defer l.close()
	id := bridge.NewID()
	l.event("connect", "connected", id, "cursor")
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	lines := make(logSink, 4)
	done := make(chan error, 1)
	go func() { done <- (command{lines: 1, follow: true}).tailLog(ctx, l.path, lines) }()
	check := func(want string) {
		t.Helper()
		select {
		case line := <-lines:
			if !strings.Contains(line, want) || strings.Contains(line, id) || !strings.Contains(line, "ref=") {
				t.Fatal(line)
			}
		case <-ctx.Done():
			t.Fatal("missing log", want)
		}
	}
	check("agent=cursor event=connect state=connected")
	l.event("request", "consumed", id, "cursor")
	check("agent=cursor event=request state=consumed")
	l.size = maxLogSize
	l.event("send", "sent", id, "codex")
	check("agent=codex event=send state=sent")
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(l.path + ".1"); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := (command{}).tailLog(ctx, l.path, &out); err != nil || out.Len() != 0 {
		t.Fatal(err, out.String())
	}
}

func TestLogRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	path, err := logPath(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(filepath.Join(dir, "elsewhere"), path); err != nil {
		t.Fatal(err)
	}
	if _, err = startLog(dir, "live"); err == nil {
		t.Fatal("followed a symlink")
	}
}
