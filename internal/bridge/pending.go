package bridge

import (
	"context"
	"strings"
	"time"
)

type pending struct {
	fileSent, imageSent    bool
	authLimited            bool
	early                  []Event
	id, session, agent     string
	receipt                Receipt
	until                  time.Time
	state, reply, delivery string
	changed                chan struct{}
	waiters                int
	reconnectBy            time.Time
	timer                  *time.Timer
	abort                  context.CancelFunc
	log                    LogEvent
	endConversation        func()
}

func (p *pending) set(state string) {
	p.state = state
	if p.log != nil {
		p.log("request", state, p.id, p.agent, nil)
	}
	if !p.active() {
		p.clearGrace()
		if p.endConversation != nil && state != "consumed" {
			p.endConversation()
		}
		p.endConversation = nil
		p.early = nil
		if p.abort != nil {
			p.abort()
		}
	}
	if state != "replied" {
		p.reply = ""
	}
	close(p.changed)
	p.changed = make(chan struct{})
}

func (p *pending) result() *Result {
	r := &Result{Status: p.state, ID: p.id, Delivery: p.delivery, FileSent: p.fileSent, ImageSent: p.imageSent}
	if p.state == "auth_expired" {
		r.Status, r.Code = "error", "AUTH_EXPIRED"
	}
	return r
}

func (p *pending) active() bool { return p.state == "waiting" || p.state == "replied" }
func (p *pending) expire(now time.Time) {
	if !p.active() {
		return
	}
	if !now.Before(p.until) {
		if p.authLimited {
			p.set("auth_expired")
		} else {
			p.set("expired")
		}
	} else if !p.reconnectBy.IsZero() && !now.Before(p.reconnectBy) {
		p.set("cancelled")
	}
}

// All request transitions run under Hub.mu, including timer callbacks.
func (p *pending) clearGrace() {
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	p.reconnectBy = time.Time{}
}

// The initial ask hands its ID to a separate wait connection. The last
// blocking waiter to leave gets the same window to reconnect. A buffered
// reply does not extend the window. Expire also checks it on every read.
func (h *Hub) allowReconnect(p *pending) {
	if !p.active() || p.waiters != 0 {
		return
	}
	deadline := time.Now().Round(0).Add(reconnectGrace)
	if p.until.Before(deadline) {
		deadline = p.until
	}
	p.reconnectBy = deadline
	p.timer = time.AfterFunc(time.Until(deadline), func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		// A previously scheduled timer may already have fired during reconnect.
		p.expire(time.Now())
	})
}

func (p *pending) cancel() {
	if p.active() {
		p.set("cancelled")
	}
}

// A shorthand cancellation is safe only for an unambiguous named session.
func (h *Hub) cancelSingle(session string) *Result {
	var target *pending
	for _, p := range h.requests {
		if p.session != session {
			continue
		}
		p.expire(time.Now())
		if !p.active() {
			continue
		}
		if target != nil {
			return Error("REQUEST_ID_REQUIRED")
		}
		target = p
	}
	if target != nil {
		target.cancel()
		return &Result{Status: "cancelled", ID: target.id}
	}
	if abort := h.prompting[session]; abort != nil {
		abort()
	}
	return &Result{Status: "cancelled"}
}

func (h *Hub) Receive(e Event) {
	if e.Sender != h.owner || e.Sender == "" || e.ID == "" || e.Parent == "" || e.Chat == "" || len(e.Text) > TextLimit || strings.TrimSpace(e.Text) == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, dup := h.seen[e.ID]; dup {
		return
	}
	for _, p := range h.requests {
		if p.receipt.ID == e.Parent && p.receipt.Chat == e.Chat {
			h.deliver(p, e)
			return
		}
	}
	// A very fast reply may precede Send's receipt. Keep a bounded set of
	// candidates only on asks already in flight, never blocking other sends.
	for _, p := range h.requests {
		if p.abort != nil && p.state == "waiting" {
			p.buffer(e)
		}
	}
}

// Deduplicate per request until the receipt establishes the actual parent.
// Marking an unmatched event as seen globally would suppress the real reply.
func (p *pending) buffer(e Event) {
	if len(p.early) >= 32 {
		return
	}
	for _, other := range p.early {
		if other.ID == e.ID {
			return
		}
	}
	p.early = append(p.early, e)
}

func (h *Hub) deliver(p *pending, e Event) {
	now := time.Now()
	p.expire(now)
	if _, dup := h.seen[e.ID]; dup || p.state != "waiting" {
		return
	}
	h.seen[e.ID] = now.Add(25 * time.Hour)
	p.reply = e.Text
	p.set("replied")
}

// Snapshots only read local metadata. Copy timestamps so the response
// outlives the lock without retaining mutable request fields.
func (p *pending) snapshot() *Result {
	res := p.result()
	if p.state == "replied" {
		res.Status = "reply_ready"
	}
	if p.active() {
		deadline := p.until
		res.Deadline = &deadline
		if !p.reconnectBy.IsZero() {
			until := p.reconnectBy
			res.ReconnectUntil = &until
		}
	}
	return res
}

func (h *Hub) resume(ctx context.Context, r Request) *Result {
	if r.Op == "cancel" && r.ID == "" {
		if r.Grant != "" {
			if _, ok := h.grants[r.scope()]; !ok {
				return Error("UNKNOWN_GRANT")
			}
			h.revoke(r.scope())
			return &Result{Status: "cancelled"}
		}
		if r.Session == "default" {
			return Error("REQUEST_ID_REQUIRED")
		}
		return h.cancelSingle(r.scope())
	}
	p := h.requests[r.ID]
	if p != nil && p.session == r.scope() {
		p.expire(time.Now())
		if r.Op == "request_status" {
			return p.snapshot()
		}
		if p.state == "auth_expired" || p.state == "expired" {
			return p.result()
		}
	}
	if _, ok := h.grants[r.scope()]; !h.demo && r.Op == "wait" && r.Session != "default" && !ok {
		return Error("SESSION_NOT_ALLOWED")
	}
	if p == nil || p.session != r.scope() {
		return Error("UNKNOWN_REQUEST")
	}
	if r.Op == "cancel" {
		p.cancel()
		return p.result()
	}
	return h.wait(ctx, p, r.Wait)
}

func (h *Hub) wait(ctx context.Context, p *pending, duration time.Duration) *Result {
	if duration < 0 || duration > 24*time.Hour {
		return Error("INVALID_WAIT")
	}
	// Only a blocking wait owns the request. A zero-duration poll never
	// postpones cleanup. Keep ownership through the identity check.
	if p.active() && duration > 0 {
		p.clearGrace()
		p.waiters++
		defer func() {
			p.waiters--
			h.allowReconnect(p)
		}()
	}
	if p.state == "waiting" && duration > 0 {
		changed := p.changed
		timer := time.NewTimer(min(duration, time.Until(p.until)))
		defer timer.Stop()
		h.mu.Unlock()
		select {
		case <-changed:
		case <-timer.C:
		case <-ctx.Done():
		}
		h.mu.Lock()
		p.expire(time.Now())
	}
	if ctx.Err() != nil {
		return Error("INTERRUPTED")
	}
	if p.state != "replied" {
		return p.result()
	}
	return h.consume(ctx, p)
}

// Only this path can return a reply body. The channel may block, so recheck
// cancellation and expiry after reacquiring the lock.
func (h *Hub) consume(ctx context.Context, p *pending) *Result {
	var err error
	if verifier, ok := h.channel.(IdentityVerifier); ok {
		h.mu.Unlock()
		verifyCtx, cancel := context.WithDeadline(ctx, p.until)
		err = verifier.Verify(verifyCtx)
		cancel()
		h.mu.Lock()
	}
	p.expire(time.Now())
	if p.state != "replied" {
		return p.result()
	}
	if ctx.Err() != nil {
		return Error("INTERRUPTED")
	}
	if err != nil {
		return Error("IDENTITY_UNVERIFIED")
	}
	res := p.result()
	res.Content = p.reply
	// Only exact end commands from the verified owner close the conversation.
	// Still return the original reply once for display in the local session.
	switch strings.TrimSpace(p.reply) {
	case "结束", "结束对话", "停止沟通", "停止对话", "/stop":
		res.Ended = true
		if p.endConversation != nil {
			p.endConversation()
		}
	}
	p.set("consumed")
	return res
}
