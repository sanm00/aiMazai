package bridge

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"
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
	r := Request{Op: "send", To: "me", Text: strings.Repeat("a", TextLimit)}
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
		if got := h.Do(ctx, Request{Op: "send", To: "me", File: &f}); got.Code != "INVALID_FILE" {
			t.Fatal(got)
		}
	}
	if len(ch.files) != 1 || len(ch.texts) != 1 {
		t.Fatal("unexpected delivery")
	}
}

func TestFileAskParentAndFailures(t *testing.T) {
	ctx := context.Background()
	ask := Request{Op: "ask", Session: "one", Agent: "codex", Text: strings.Repeat("x", TextLimit+1), Timeout: time.Hour}
	ch := &fileSpy{}
	h := New(ch, "self", true, nil)
	bad := ask
	bad.To = "other"
	if got := h.Do(ctx, bad); got.Code != AskSelfOnly || len(ch.files) != 0 {
		t.Fatal(got)
	}
	q := h.Do(ctx, ask)
	if !q.FileSent || q.Status != "waiting" || len(ch.texts) != 1 || !strings.Contains(ch.texts[0], "截止时间") || strings.Contains(ch.texts[0], "xxx") || string(ch.files[0].Data) != ask.Text {
		t.Fatal(q)
	}
	w := Request{Op: "wait", Session: ask.Session, Agent: ask.Agent, ID: q.ID}
	h.Receive(Event{ID: "1", Chat: "chat", Parent: "file", Sender: "self", Text: "ignore"})
	if got := h.Do(ctx, w); got.Status != "waiting" {
		t.Fatal(got)
	}
	h.Receive(Event{ID: "2", Chat: "chat", Parent: "prompt", Sender: "self", Text: "continue"})
	if got := h.Do(ctx, w); !got.FileSent || got.Content != "continue" {
		t.Fatal(got)
	}
	ch.failPrompt = true
	if got := h.Do(ctx, ask); got.Code != "SEND_UNCONFIRMED" || got.Delivery != "partial" || !got.FileSent || got.ID != "" {
		t.Fatal(got)
	}
	if got := h.Do(ctx, Request{Op: "status"}); got.Waiting != 0 {
		t.Fatal(got)
	}
	ch.onFile = func() { h.Do(ctx, Request{Op: "revoke", All: true}) }
	if got := h.Do(ctx, ask); got.Status != "cancelled" || got.Delivery != "partial" || !got.FileSent || len(ch.texts) != 2 {
		t.Fatal("prompt after cancellation", got)
	}
}

func TestImageQuestion(t *testing.T) {
	ctx := context.Background()
	ch := &fileSpy{image: true}
	h := New(ch, "self", true, nil)
	ask := Request{Op: "ask", Session: "trial", Timeout: time.Hour, File: &File{Name: "hi.png", Data: []byte("fixture")}}
	q := h.Do(ctx, ask)
	if !q.ImageSent || !q.FileSent || q.Status != "waiting" || !strings.HasPrefix(ch.texts[0], "图片已发送。") {
		t.Fatal(q)
	}
	h.Receive(Event{ID: "1", Chat: "chat", Parent: "prompt", Sender: "self", Text: "ok"})
	if r := h.Do(ctx, Request{Op: "wait", Session: "trial", ID: q.ID}); !r.ImageSent || r.Content != "ok" {
		t.Fatal(r)
	}
	ch.failPrompt = true
	if r := h.Do(ctx, ask); !r.ImageSent || !r.FileSent || r.Code != "SEND_UNCONFIRMED" || len(ch.files) != 2 {
		t.Fatal(r)
	}
}
