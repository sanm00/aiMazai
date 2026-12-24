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
	"mazai/internal/feishu"
)

func TestFileInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(path, []byte{0, 255}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, path+".link"); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"ask", "--file", path, "body"}, {"ask", "--file", path, "--stdin"}, {"ask", "--file", dir}, {"ask", "--file", path + ".link"}, {"ask", "--file", "https://example.invalid/file"}, {"ask", "--file", ""}, {"ask", "--stdin"}} {
		if _, err := parse(args, bytes.NewReader([]byte{255})); err == nil {
			t.Fatal(args)
		}
	}
	r, err := parse([]string{"send", "--file", path, "--to", "me"}, nil)
	if err != nil || r.File.Name != "report.pdf" || !bytes.Equal(r.File.Data, []byte{0, 255}) {
		t.Fatal(r, err)
	}
	for _, size := range []int64{0, bridge.FileLimit + 1} {
		if err := os.Truncate(path, size); err != nil {
			t.Fatal(err)
		}
		if _, err := parse([]string{"ask", "--file", path}, nil); err == nil {
			t.Fatal(size)
		}
	}
}

func TestFeishuFileQuestion(t *testing.T) {
	dir := t.TempDir()
	fixture, err := os.ReadFile("../../tests/fixtures/lark-cli.sh")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lark-cli"), fixture, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ch, err := feishu.Discover(ctx)
	if err != nil {
		t.Fatal(err)
	}
	h := newHub(ctx, ch, ch.Owner(), false, func(context.Context, string, string) *bridge.Result { return nil }, make(chan error, 1))
	if r := h.Do(ctx, bridge.Request{Op: "authorize", Session: "trial"}); r.Status != "authorized" {
		t.Fatal(r)
	}
	text := strings.Repeat("保留原文\r\n", 2000)
	q := h.Do(ctx, bridge.Request{Op: "ask", Session: "trial", Text: text, Timeout: time.Hour})
	if q.Status != "waiting" || !q.FileSent {
		t.Fatal(q)
	}
	got := h.Do(ctx, bridge.Request{Op: "wait", Session: "trial", ID: q.ID, Wait: time.Second})
	if got.Content != "received" || !got.FileSent {
		t.Fatal(got)
	}
	read := func(name string) string {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	if read("upload") != text || strings.Contains(read("body"), "保留原文") || !strings.Contains(read("body"), "截止时间") {
		t.Fatal("file and prompt mixed")
	}
	if strings.Fields(read("files-sent"))[1] == strings.TrimSpace(read("text-keys")) {
		t.Fatal("shared idempotency key")
	}
	if err := os.WriteFile(filepath.Join(dir, "drift"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if got := h.Do(ctx, bridge.Request{Op: "send", To: "me", Text: text}); got.Code != "IDENTITY_UNVERIFIED" || strings.Count(read("files-sent"), "\n") != 1 {
		t.Fatal(got)
	}
}
