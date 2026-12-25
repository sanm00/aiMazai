package bridge

import (
	"context"
	"slices"
	"sort"
	"time"

	"mazai/internal/agent"
)

const DefaultAuthorizationTTL = 24 * time.Hour

type Lifetime struct {
	AuthorizedAt     time.Time  `json:"authorized_at"`
	ExpiresAt        time.Time  `json:"expires_at"`
	RemainingSeconds int64      `json:"remaining_seconds"`
	IdleExpiresAt    *time.Time `json:"idle_expires_at,omitempty"`
}

type SessionInfo struct {
	Agent   string `json:"agent"`
	Ref     string `json:"ref"`
	Channel string `json:"channel"`
	State   string `json:"state"`
	Lifetime
}

type connection struct {
	SessionInfo
	ctx       context.Context
	stop      context.CancelFunc
	inbox     chan string
	receipt   Receipt
	seen      map[string]bool
	early     []Event
	idleTimer *time.Timer
}

func (c *connection) life(now time.Time) Lifetime {
	life := c.Lifetime
	life.RemainingSeconds = max(0, int64(c.ExpiresAt.Sub(now)/time.Second))
	return life
}

func (h *Hub) connect(request context.Context, r Request) *Result {
	a := h.Agents[r.Agent]
	if a == nil {
		return Error("AGENT_UNSUPPORTED")
	}
	if r.Session == "default" || !SessionName.MatchString(r.Session) {
		return Error("SESSION_REQUIRED")
	}
	if _, ok := h.channel.(Subscriber); !ok || h.approve == nil {
		return Error("CONNECT_UNAVAILABLE")
	}
	key := r.scope()
	ctx, cancel := context.WithCancel(request)
	h.mu.Lock()
	h.prune(time.Now())
	if h.closed || h.prompting[key] != nil || h.connections[key] != nil {
		h.mu.Unlock()
		cancel()
		return Error("ALREADY_CONNECTED")
	}
	h.prompting[key] = cancel
	h.workers.Add(1)
	h.mu.Unlock()
	defer h.workers.Done()
	defer func() { cancel(); h.mu.Lock(); delete(h.prompting, key); h.mu.Unlock() }()
	s, err := a.Open(ctx, r.Session)
	if err != nil {
		return Error("AGENT_UNAVAILABLE")
	}
	owned := true
	defer func() {
		if owned {
			s.Close()
		}
	}()
	first, err := s.Read(ctx)
	if err != nil || first.Turn == "" {
		return Error("SESSION_UNAVAILABLE")
	}
	// A separate Codex reader can temporarily report an active turn as interrupted.
	// Never publish a pre-existing answer, even if connect is called while idle.
	if !activeTurn(first) {
		return Error("ACTIVE_TURN_REQUIRED")
	}
	if problem := h.approve(ctx, key, first.Project); problem != nil {
		return problem
	}
	now, err := s.Read(ctx)
	if err != nil || !sameTurn(first, now) || !activeTurn(now) {
		return Error("SESSION_CHANGED")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil || h.closed {
		return Error("INTERRUPTED")
	}
	start := time.Now().Round(0)
	end := start.Add(h.AuthorizationTTL)
	live, stop := context.WithDeadline(context.Background(), end)
	c := &connection{
		SessionInfo: SessionInfo{
			Agent: r.Agent, Ref: randomID()[:12], Channel: h.channel.Name(), State: "running",
			Lifetime: Lifetime{AuthorizedAt: start, ExpiresAt: end},
		},
		ctx: live, stop: stop, inbox: make(chan string, inboxLimit), seen: make(map[string]bool),
	}
	h.connections[key] = c
	res := &Result{Status: "connected"}
	if r.Op == "send" {
		// Reserve the connection before sending so even replies racing the
		// receipt are matched. Both client cancellation and disconnect apply.
		h.setStateLocked(c, "notifying")
		sendCtx, cancelSend := context.WithCancel(live)
		stopCancel := context.AfterFunc(ctx, cancelSend)
		h.mu.Unlock()
		receipt, sent := h.send(sendCtx, r)
		stopCancel()
		cancelSend()
		h.mu.Lock()
		if sent.Status == "sent" && ctx.Err() == nil && live.Err() == nil {
			h.bindReceipt(key, c, receipt)
		} else if h.connections[key] == c {
			h.remove(key, "delivery_stopped")
		}
		connected := h.connections[key] == c
		sent.Authorized = &connected
		if !connected {
			return sent
		}
		res = sent
		h.setStateLocked(c, "running")
		// The watcher never needs the outbound content or attachment.
		r.Text, r.File = "", nil
	}
	owned = false
	h.workers.Add(1)
	go h.watch(r, c, s, first)
	life := c.life(time.Now())
	res.Agent, res.Ref, res.Lifetime = r.Agent, c.Ref, &life
	return res
}

func activeTurn(s agent.Snapshot) bool {
	return len(s.Queue) == 0 && s.Final == "" && (s.Status == "inProgress" || s.Status == "interrupted")
}

func sameTurn(a, b agent.Snapshot) bool {
	return a.Turn == b.Turn && a.Project == b.Project && slices.Equal(a.Inputs, b.Inputs)
}

func (h *Hub) sessions(now time.Time) []SessionInfo {
	rows := make([]SessionInfo, 0, len(h.connections))
	for _, c := range h.connections {
		row := c.SessionInfo
		row.Lifetime = c.life(now)
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Ref < rows[j].Ref })
	return rows
}

// Start only after a confirmed result, with no accepted follow-up waiting.
// The authorization deadline always wins if it comes first.
func (h *Hub) startIdle(key string, c *connection) {
	until := time.Now().Round(0).Add(h.IdleTimeout)
	if c.ctx.Err() != nil || len(c.inbox) != 0 || !until.Before(c.ExpiresAt) {
		return
	}
	c.IdleExpiresAt = &until
	c.idleTimer = time.AfterFunc(h.IdleTimeout, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		// Stop cannot cancel a callback already waiting on the lock.
		if c.IdleExpiresAt == &until {
			h.remove(key, "idle_timeout")
		}
	})
}

func (c *connection) stopIdle() {
	if c.idleTimer != nil {
		c.idleTimer.Stop()
		c.idleTimer = nil
		c.IdleExpiresAt = nil
	}
}

func (h *Hub) remove(key, reason string) {
	if c := h.connections[key]; c != nil {
		delete(h.connections, key)
		c.stopIdle()
		c.stop()
		if h.Log != nil {
			h.Log("connection", reason, c.Ref, c.Agent, nil)
		}
	}
}

// Called under h.mu. Pending approvals also count when resolving a bare ID.
func (h *Hub) sessionKey(r Request) (string, *Result) {
	if r.Agent != "unknown" || r.Session == "" || r.Session == "default" {
		return r.scope(), nil
	}
	var key string
	for name := range h.Agents {
		candidate := name + "/" + r.Session
		if h.connections[candidate] == nil && h.prompting[candidate] == nil {
			continue
		}
		if key != "" {
			return "", Error("AMBIGUOUS_SESSION")
		}
		key = candidate
	}
	return key, nil
}

func (h *Hub) disconnect(r Request) *Result {
	switch {
	case r.All:
		for key := range h.connections {
			h.remove(key, "disconnected")
		}
		for _, cancel := range h.prompting {
			cancel()
		}
	case r.Ref != "":
		for key, c := range h.connections {
			if c.Ref == r.Ref {
				h.remove(key, "disconnected")
				return &Result{Status: "disconnected"}
			}
		}
		return Error("UNKNOWN_REF")
	default:
		if r.Session == "" || r.Session == "default" {
			return Error("SESSION_REQUIRED")
		}
		key, problem := h.sessionKey(r)
		if problem != nil {
			return problem
		}
		if h.connections[key] == nil && h.prompting[key] == nil {
			return Error("UNKNOWN_SESSION")
		}
		if cancel := h.prompting[key]; cancel != nil {
			cancel()
		}
		h.remove(key, "disconnected")
	}
	return &Result{Status: "disconnected"}
}
func (h *Hub) prune(now time.Time) {
	for key, c := range h.connections {
		if !now.Before(c.ExpiresAt) {
			h.remove(key, "expired")
		} else if c.IdleExpiresAt != nil && !now.Before(*c.IdleExpiresAt) {
			h.remove(key, "idle_timeout")
		}
	}
}
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	h.disconnect(Request{All: true})
	h.mu.Unlock()
	h.workers.Wait()
}
