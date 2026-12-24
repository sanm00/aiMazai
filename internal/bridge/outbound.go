package bridge

import (
	"context"
	"strings"
	"time"
)

// send runs with mu held except during calls to the channel.
func (h *Hub) send(ctx context.Context, r Request) (result *Result) {
	if r.File == nil && len(r.Text) > TextLimit {
		if len(r.Text) > FileLimit {
			return Error("FILE_TOO_LARGE")
		}
		if strings.TrimSpace(r.Text) == "" {
			return Error("INVALID_TEXT")
		}
		r.SetText([]byte(r.Text))
	}
	if r.File != nil {
		if r.Text != "" || !r.File.Valid() {
			return Error("INVALID_FILE")
		}
		limit := h.maxFileBytes()
		if limit <= 0 {
			return Error("FILE_UNSUPPORTED")
		}
		if len(r.File.Data) > limit {
			return Error("FILE_TOO_LARGE")
		}
	} else if strings.TrimSpace(r.Text) == "" {
		return Error("INVALID_TEXT")
	}
	id := NewID()
	if h.Log != nil {
		h.Log(r.Op, "start", id, r.Agent, nil)
		defer func() {
			if result != nil {
				state := result.Status
				if result.NotificationOnly {
					state = "notification_only"
				}
				if result.Code != "" {
					state = result.Code
				}
				h.Log(r.Op, state, id, r.Agent, result.Diagnostic)
			}
		}()
	}
	var target Target
	var p *pending
	if r.Op == "ask" {
		if r.To != "" || r.Department != "" {
			return Error(AskSelfOnly)
		}
		if _, ok := h.channel.(Subscriber); !ok {
			return Error("ASK_UNSUPPORTED")
		}
		if r.Timeout <= 0 || r.Timeout > 24*time.Hour {
			return Error("INVALID_ASK")
		}
		end, interactive, problem := h.approval(r)
		if problem != nil {
			return problem
		}
		if interactive {
			// Both deadlines include time the machine spends asleep.
			p = &pending{
				id: id, session: r.scope(), agent: r.Agent, until: time.Now().Round(0).Add(r.Timeout),
				state: "waiting", changed: make(chan struct{}), log: h.Log,
			}
			if r.Grant != "" {
				scope := p.session
				p.endConversation = func() { h.removeGrant(scope, "ended") }
			}
			if !end.IsZero() && !end.After(p.until) {
				p.until = end
				p.authLimited = true
			}
			r.Text += "\n\n请引用本条消息回复下一步。截止时间 " + p.until.Format("2006-01-02 15:04:05 -07:00")
		} else if r.File == nil {
			r.Text += "\n\n仅通知：远程交互未授权或已失效，回复不会交给 Agent。"
		}
		target = Target{Name: "me"}
	} else {
		if strings.TrimSpace(r.To) == "" || len(r.To) > 200 || len(r.Department) > 300 || (r.Department != "" && r.To == "me") {
			return Error("INVALID_RECIPIENT")
		}
		target = Target{Name: r.To, Department: r.Department}
	}
	if p != nil {
		h.requests[id] = p
		ctx, p.abort = context.WithDeadline(ctx, p.until)
		defer func() {
			p.abort()
			p.abort = nil
			p.early = nil
		}()
	}
	receipt, problem := h.deliverOutbound(ctx, target, r, id, p)
	if problem == nil && (receipt.ID == "" || receipt.Chat == "") {
		problem = Error("SEND_UNCONFIRMED")
	}
	delivery := deliveryState(problem, p != nil && p.fileSent)
	if p != nil {
		p.delivery = delivery
		// A cancellation or expiry while the adapter was running takes
		// precedence over its resulting I/O error.
		p.expire(time.Now())
		if !p.active() {
			return p.result()
		}
	}
	if problem != nil {
		problem.Delivery = delivery
		if p != nil {
			problem.FileSent, problem.ImageSent = p.fileSent, p.imageSent
			p.cancel()
			delete(h.requests, id)
		}
		return problem
	}
	if p == nil {
		return &Result{Status: "sent", Delivery: delivery, FileSent: r.File != nil, ImageSent: receipt.Image, NotificationOnly: r.Op == "ask"}
	}
	p.receipt = receipt

	if ctx.Err() != nil {
		p.cancel()
	}
	h.allowReconnect(p)
	// Return a receipt even for an early reply. The wait operation
	// still performs identity verification and single-use delivery.
	receiptResult := p.result()
	for _, e := range p.early {
		if e.Chat == receipt.Chat && e.Parent == receipt.ID {
			h.deliver(p, e)
		}
	}
	return receiptResult
}

// deliveryState describes the channel receipt independently of the reply lifecycle.
// Adapters must report SEND_UNCONFIRMED when publication cannot be ruled out.
func deliveryState(problem *Result, fileSent bool) string {
	switch {
	case problem == nil:
		return "confirmed"
	case fileSent:
		return "partial"
	case problem.Code == "SEND_UNCONFIRMED" || problem.Code == "INTERRUPTED":
		return "uncertain"
	default:
		return "failed"
	}
}
