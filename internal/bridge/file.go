package bridge

import (
	"context"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	TextLimit = 16 << 10
	// Bound memory independently of each adapter's own upload limit.
	FileLimit = 30_000_000
)

// File carries a display name and a snapshot, never a path for the service to open.
type File struct {
	Name string
	Data []byte `json:"-"`
}

type FileSender interface {
	MaxFileBytes() int
	SendFile(context.Context, Target, File, string) (Receipt, *Result)
}

func (f File) Valid() bool {
	return len(f.Data) > 0 && len(f.Data) <= FileLimit && len(f.Name) <= 255 &&
		strings.TrimSpace(f.Name) != "" && f.Name != "." && f.Name != ".." &&
		!strings.ContainsAny(f.Name, "/\\") && utf8.ValidString(f.Name) &&
		strings.IndexFunc(f.Name, unicode.IsControl) < 0
}

// SetText preserves the original bytes before any reply instructions are added.
func (r *Request) SetText(data []byte) {
	if len(data) > TextLimit {
		r.File = &File{Name: "message.md", Data: data}
		r.Text = ""
	} else {
		r.File = nil
		r.Text = string(data)
	}
}

func (h *Hub) maxFileBytes() int {
	if ch, ok := h.channel.(FileSender); ok {
		return min(FileLimit, ch.MaxFileBytes())
	}
	return 0
}

// Called with mu held. Keep the file and the follow-up prompt distinct,
// and never issue the prompt after cancellation or approval expiry.
func (h *Hub) deliverOutbound(ctx context.Context, target Target, r Request, id string, p *pending) (Receipt, *Result) {
	if r.File != nil {
		sender := h.channel.(FileSender)
		h.mu.Unlock()
		receipt, problem := sender.SendFile(ctx, target, *r.File, id+"-file")
		h.mu.Lock()
		if problem != nil {
			return Receipt{}, problem
		}
		if receipt.ID == "" || receipt.Chat == "" {
			return Receipt{}, Error("SEND_UNCONFIRMED")
		}
		if p == nil {
			return receipt, nil
		}
		p.fileSent, p.imageSent = true, receipt.Image
		if receipt.Image {
			r.Text = "图片已发送。" + r.Text
		} else {
			r.Text = "文件已发送。" + r.Text
		}
		p.expire(time.Now())
		if ctx.Err() != nil {
			p.cancel()
		}
		if !p.active() {
			return Receipt{}, p.result()
		}
		// Only the separate prompt can be replied to.
		p.early = nil
	}
	h.mu.Unlock()
	receipt, problem := h.channel.Send(ctx, target, r.Text, id)
	h.mu.Lock()
	return receipt, problem
}
