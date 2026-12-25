package bridge

import (
	"context"
	"io"
	"strings"
	"testing"
)

type fileSpy struct {
	Demo
	files      []File
	texts      []string
	image      bool
	failPrompt bool
	onFile     func()
}

func (*fileSpy) MaxFileBytes() int { return TextLimit + 1 }
func (s *fileSpy) SendFile(ctx context.Context, t Target, f File, key string) (Receipt, *Result) {
	s.files = append(s.files, f)
	if s.onFile != nil {
		s.onFile()
	}
	return Receipt{ID: "file", Chat: "chat", Image: s.image}, nil
}
func (s *fileSpy) Send(ctx context.Context, t Target, text, key string) (Receipt, *Result) {
	s.texts = append(s.texts, text)
	if s.failPrompt {
		return Receipt{}, Error("SEND_UNCONFIRMED")
	}
	return Receipt{ID: "prompt", Chat: "chat"}, nil
}

func TestFileBoundaries(t *testing.T) {
	ctx := context.Background()
	ch := &fileSpy{}
	h := New(ch, "self", true, nil)
	r := Request{Op: "send", To: "me", OneWay: true, Text: strings.Repeat("a", TextLimit)}
	if got := h.Do(ctx, r); got.Status != "sent" || got.FileSent || len(ch.texts) != 1 {
		t.Fatal(got)
	}
	r.Text += "\n"
	if got := h.Do(ctx, r); !got.FileSent || len(ch.files) != 1 || string(ch.files[0].Data) != r.Text || ch.files[0].Name != "message.md" {
		t.Fatal(got)
	}
	other := New(pushOnly{Demo{io.Discard}}, "self", true, nil)
	if got := other.Do(ctx, r); got.Code != "FILE_UNSUPPORTED" {
		t.Fatal(got)
	}
	r.Text += "a"
	if got := h.Do(ctx, r); got.Code != "FILE_TOO_LARGE" {
		t.Fatal(got)
	}
	for _, f := range []File{{Name: "empty"}, {Name: "../x", Data: []byte("x")}, {Name: "unsafe\nname", Data: []byte("x")}} {
		if got := h.Do(ctx, Request{Op: "send", To: "me", OneWay: true, File: &f}); got.Code != "INVALID_FILE" {
			t.Fatal(got)
		}
	}
	if len(ch.files) != 1 || len(ch.texts) != 1 {
		t.Fatal("unexpected delivery")
	}
}
