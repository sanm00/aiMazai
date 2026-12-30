package bridge

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A mention must travel with the group message, never as a separate send
// or as an attachment after automatic conversion of a long body.
func (r Request) ValidMentions() bool {
	if r.Op != "send" || strings.TrimSpace(r.Group) == "" || r.To != "" || r.Department != "" ||
		r.OneWay || r.File != nil || len(r.Text) > TextLimit {
		return false
	}
	for _, name := range r.Mentions {
		if name == "" || len(name) > 256 || !utf8.ValidString(name) || strings.TrimSpace(name) != name ||
			strings.IndexFunc(name, unicode.IsControl) >= 0 || strings.EqualFold(name, "all") || name == "所有人" {
			return false
		}
	}
	return true
}

func (h *Hub) send(ctx context.Context, r Request) (receipt Receipt, result *Result) {
	if r.File == nil && len(r.Text) > TextLimit {
		if len(r.Text) > FileLimit {
			return receipt, Error("FILE_TOO_LARGE")
		}
		if strings.TrimSpace(r.Text) == "" {
			return receipt, Error("INVALID_TEXT")
		}
		r.SetText([]byte(r.Text))
	}
	if r.File != nil {
		if r.Text != "" || !r.File.Valid() {
			return receipt, Error("INVALID_FILE")
		}
		limit := h.maxFileBytes()
		if limit <= 0 {
			return receipt, Error("FILE_UNSUPPORTED")
		}
		if len(r.File.Data) > limit {
			return receipt, Error("FILE_TOO_LARGE")
		}
	} else if strings.TrimSpace(r.Text) == "" {
		return receipt, Error("INVALID_TEXT")
	}
	id := NewID()
	if h.Log != nil {
		h.Log(r.Op, "start", id, r.Agent, nil)
		defer func() {
			if result != nil {
				state := result.Status
				if result.Code != "" {
					state = result.Code
				}
				h.Log(r.Op, state, id, r.Agent, result.Diagnostic)
			}
		}()
	}
	var target Target
	if r.Group != "" {
		if r.To != "" || r.Department != "" || strings.TrimSpace(r.Group) == "" || len(r.Group) > 256 {
			return receipt, Error("INVALID_RECIPIENT")
		}
		if ch, ok := h.channel.(GroupChannel); !ok || !ch.SupportsGroups() {
			return receipt, Error("GROUP_UNSUPPORTED")
		}
		target = Target{Group: r.Group, Mentions: r.Mentions}
	} else {
		if strings.TrimSpace(r.To) == "" || len(r.To) > 200 || len(r.Department) > 300 || (r.Department != "" && r.To == "me") {
			return receipt, Error("INVALID_RECIPIENT")
		}
		target = Target{Name: r.To, Department: r.Department, OneWay: r.OneWay}
	}
	if r.File != nil {
		receipt, result = h.channel.(FileSender).SendFile(ctx, target, *r.File, id+"-file")
	} else {
		receipt, result = h.channel.Send(ctx, target, r.Text, id)
	}
	if result == nil && (receipt.ID == "" || receipt.Chat == "") {
		result = Error("SEND_UNCONFIRMED")
	}
	if result != nil {
		result.Delivery = "failed"
		if result.Code == "SEND_UNCONFIRMED" || result.Code == "INTERRUPTED" {
			result.Delivery = "uncertain"
		}
		return receipt, result
	}
	return receipt, &Result{Status: "sent", Delivery: "confirmed", FileSent: r.File != nil, ImageSent: receipt.Image}
}
