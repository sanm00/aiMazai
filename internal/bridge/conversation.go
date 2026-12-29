package bridge

import (
	"context"
	"slices"
	"strings"
	"time"

	"mazai/internal/agent"
)

const inboxLimit = 32

// Only the newest confirmed notification of this connection is addressable.
// An inactive grant has no connection and cannot accept any event.
func (h *Hub) Receive(e Event) {
	if e.Sender == "" || e.Sender != h.owner || e.Chat == "" || e.Parent == "" || e.ID == "" || len(e.Text) > TextLimit || strings.TrimSpace(e.Text) == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(time.Now())
	for k, c := range h.connections {
		if c.receipt.Chat != e.Chat || c.receipt.ID != e.Parent {
			continue
		}
		// A superseded receipt can still revoke access during delivery.
		if c.State != "notifying" || isStop(e.Text) {
			h.accept(k, c, e)
		}
		return
	}
	// A provider can deliver a fast reply before Send returns its message ID.
	// Hold only bounded candidates, and match again against the actual receipt.
	for k, c := range h.connections {
		if c.State != "notifying" || c.seen[e.ID] || slices.ContainsFunc(c.early, func(v Event) bool { return v.ID == e.ID }) {
			continue
		}
		// Any dropped candidate could be a stop for this pending receipt.
		if len(c.early) >= inboxLimit {
			h.remove(k, "overflow")
			continue
		}
		c.early = append(c.early, e)
	}
}

// Called under h.mu. Only release buffered replies for this confirmed receipt.
func (h *Hub) bindReceipt(key string, c *connection, receipt Receipt) {
	c.receipt = receipt
	for _, e := range c.early {
		if e.Chat == receipt.Chat && e.Parent == receipt.ID && h.connections[key] == c {
			h.accept(key, c, e)
		}
	}
	c.early = nil
}

func isStop(text string) bool {
	switch strings.TrimSpace(text) {
	case "结束", "结束会话", "结束对话", "/stop":
		return true
	}
	return false
}

func (h *Hub) accept(k string, c *connection, e Event) {
	if c.seen[e.ID] {
		return
	}
	if isStop(e.Text) {
		h.remove(k, "ended")
		return
	}
	// Bound memory even if an authorized IM account floods the listener.
	if len(c.seen) >= 4096 {
		h.remove(k, "overflow")
		return
	}
	c.seen[e.ID] = true
	select {
	case c.inbox <- e.Text:
		c.stopIdle()
	default:
		h.remove(k, "overflow")
	}
}

func (h *Hub) verify(ctx context.Context) bool {
	if v, ok := h.channel.(IdentityVerifier); ok && v.Verify(ctx) != nil {
		return false
	}
	return ctx.Err() == nil
}

func (h *Hub) setState(c *connection, state string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.setStateLocked(c, state)
}

// Return false if another request retired this watcher before it could
// reserve the next send or queue operation.
func (h *Hub) setStateLocked(c *connection, state string) bool {
	if c.ctx.Err() != nil {
		return false
	}

	if c.State != state && h.Log != nil {
		h.Log("turn", state, c.Ref, c.Agent, nil)
	}
	if state == "notifying" && c.delivery == nil {
		c.delivery = make(chan struct{})
	} else if state != "notifying" && c.delivery != nil {
		// Successful sends leave this state only after binding early replies.
		// A failed send revokes the grant and cancels the waiting request.
		close(c.delivery)
		c.delivery = nil
	}
	c.State = state
	return true
}

// One worker per approved session. No channel, model or RPC I/O under Hub.mu.
func (h *Hub) watch(r Request, c *connection, s agent.Session) {
	defer h.workers.Done()
	defer s.Close()
	ctx := c.ctx
	ticker := time.NewTicker(h.poll)
	defer ticker.Stop()
	reason := "agent_unavailable"
	var outstanding agent.Submission
	defer func() {
		h.mu.Lock()
		if h.connections[r.scope()] == c {
			if ctx.Err() == context.DeadlineExceeded {
				reason = "expired"
			}
			h.remove(r.scope(), reason)
		}
		h.mu.Unlock()
		if outstanding.Input.ClientID != "" {
			h.withdraw(r, c, s, outstanding)
		}
	}()
	// A direct self-send has already delivered this turn's payload. Wait
	// for the local turn to finish before consuming any early replies.
	initialSent := r.Op == "send"
	notified := false
	var submitted time.Time
	var interrupted time.Time
	for {
		var text string
		var next <-chan string
		if notified && outstanding.QueueID == "" {
			next = c.inbox
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case text = <-next:
		}
		if text != "" && !h.verify(ctx) {
			reason = "identity_unverified"
			return
		}
		snap, err := s.Read(ctx)
		if err != nil {
			return
		}
		if ctx.Err() != nil || !time.Now().Before(c.ExpiresAt) {
			reason = "expired"
			return
		}
		if snap.Instance != c.current.Instance || snap.Project != c.current.Project {
			reason = "session_changed"
			return
		}
		if len(snap.Queue) > 0 && (len(snap.Queue) != 1 || outstanding.QueueID == "" || snap.Queue[0] != outstanding) {
			reason = "local_takeover"
			return
		}
		if outstanding.QueueID != "" {
			if sameTurn(c.current, snap) {
				if time.Since(submitted) > 30*time.Second {
					reason = "unclaimed"
					return
				}
				continue
			}
			// Only one new turn containing exactly the input we submitted may leave
			// the Mac. Another user item, including steer, invalidates the binding.
			if snap.Previous != c.current.Turn || len(snap.Inputs) != 1 || snap.Inputs[0] != outstanding.Input {
				reason = "local_takeover"
				return
			}
			outstanding = agent.Submission{}
			notified = false
			interrupted = time.Time{}
			// Record the claimed remote turn before allowing a local handoff.
			h.mu.Lock()
			c.current = agent.Snapshot{Instance: snap.Instance, Project: snap.Project, Turn: snap.Turn, Inputs: snap.Inputs}
			h.setStateLocked(c, "running")
			h.mu.Unlock()
		} else if !sameTurn(c.current, snap) {
			reason = "local_takeover"
			return
		}

		if snap.Status == "failed" {
			reason = "turn_failed"
			return
		}
		if snap.Status == "interrupted" {
			// Stored views can show this throughout a live turn. Never resubmit.
			if interrupted.IsZero() {
				interrupted = time.Now()
			}
			if text != "" || notified {
				reason = "turn_changed"
				return
			}
			if time.Since(interrupted) > 30*time.Second {
				h.setState(c, "unknown")
			}
			continue
		}
		interrupted = time.Time{}
		if snap.Status != "completed" {
			if notified || snap.Status != "inProgress" {
				reason = "turn_changed"
				return
			}
			continue
		}
		var receipt Receipt
		if !notified && !initialSent {
			if strings.TrimSpace(snap.Final) == "" {
				reason = "no_final_answer"
				return
			}
			if !h.verify(ctx) {
				reason = "identity_unverified"
				return
			}
			// Recheck after potentially slow IM identity validation.
			latest, err := s.Read(ctx)
			if err != nil || ctx.Err() != nil || latest.Instance != c.current.Instance || latest.Project != c.current.Project || latest.Turn == "" {
				reason = "session_changed"
				return
			}
			// Local input during verification has the same effect as input
			// observed at the start of a poll: discard the result, keep approval.
			if !sameTurn(c.current, latest) || len(latest.Queue) != 0 {
				reason = "local_takeover"
				return
			}
			if latest.Status != "completed" || latest.Final != snap.Final {
				reason = "session_changed"
				return
			}
			if !h.setState(c, "notifying") {
				return
			}
			var res *Result
			receipt, res = h.send(ctx, Request{Op: "notify", Agent: r.Agent, To: "me", Text: snap.Final})
			if res.Status != "sent" {
				reason = "notify_failed"
				return
			}
		}
		if !notified {
			h.mu.Lock()
			if !initialSent {
				h.bindReceipt(r.scope(), c, receipt)
			}
			initialSent = false
			h.setStateLocked(c, "listening")
			h.startIdle(r.scope(), c)
			h.mu.Unlock()
			notified = true
		}
		if text != "" {
			if !time.Now().Before(c.ExpiresAt) || !h.setState(c, "queued") {
				reason = "expired"
				return
			}
			outstanding.Input = agent.Input{ClientID: randomID(), Text: text}
			submitted = time.Now()
			outstanding.QueueID, err = s.Submit(ctx, outstanding.Input)
			if err != nil || outstanding.QueueID == "" {
				reason = "delivery_unknown"
				return
			}
		}
	}
}

// Never withdraw someone else's queued submission. Already started turns
// remain under local control and cannot safely be recalled.
func (h *Hub) withdraw(r Request, c *connection, s agent.Session, sub agent.Submission) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.Withdraw(ctx, sub)
	if err != nil {
		if fresh, e := h.adapter(r).Open(ctx, r.Session); e == nil {
			defer fresh.Close()
			err = fresh.Withdraw(ctx, sub)
		}
	}
	if err != nil && h.Log != nil {
		h.Log("turn", "withdraw_unconfirmed", c.Ref, r.Agent, nil)
	}
}
