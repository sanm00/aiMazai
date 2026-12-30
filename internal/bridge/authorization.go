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

// A hub is bound to one account and channel. A grant is scoped further by
// agent/session and project. It never holds a receipt, queue or conversation.
type grant struct {
	SessionInfo
	project, instance string
}

func (g grant) info(c *connection, now time.Time) SessionInfo {
	info := g.SessionInfo
	if c != nil {
		info = c.SessionInfo
	}
	info.RemainingSeconds = max(0, int64(info.ExpiresAt.Sub(now)/time.Second))
	return info
}

type connection struct {
	SessionInfo
	current   agent.Snapshot
	delivery  chan struct{}
	ctx       context.Context
	stop      context.CancelFunc
	inbox     chan string
	receipt   Receipt
	seen      map[string]bool
	early     []Event
	idleTimer *time.Timer
}

// Under h.mu, only an observer without pending work may yield to a new turn.
func (c *connection) canYield() bool {
	switch c.State {
	case "running", "unknown", "listening":
		return len(c.inbox) == 0
	default:
		return false
	}
}

// Resolve the caller's host per request, including cleanup after a lost
// submission receipt. Never change the shared adapter or the service PATH.
func (h *Hub) adapter(r Request) agent.Adapter {
	a := h.Agents[r.Agent]
	if local, ok := a.(interface{ WithBinDir(string) agent.Adapter }); ok && r.AgentBinDir != "" {
		return local.WithBinDir(r.AgentBinDir)
	}
	return a
}

func (h *Hub) connect(request context.Context, r Request) *Result {
	a := h.adapter(r)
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
	existing := h.connections[key]
	if h.closed || h.prompting[key] != nil || (existing != nil && !existing.canYield() && existing.delivery == nil) {
		h.mu.Unlock()
		cancel()
		return Error("ALREADY_CONNECTED")
	}
	h.prompting[key] = cancel
	h.workers.Add(1)
	h.mu.Unlock()
	defer h.workers.Done()
	defer cancel()
	pending := true
	defer func() {
		if pending {
			h.mu.Lock()
			delete(h.prompting, key)
			h.mu.Unlock()
		}
	}()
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

	h.mu.Lock()
	h.prune(time.Now())
	// Pin the requested input before waiting. A receipt may arrive after a
	// local steer, a disconnect, or even the start of a different task.
	if existing != nil && existing.delivery != nil && h.connections[key] == existing {
		if sameTurn(existing.current, first) || len(existing.inbox) != 0 {
			h.mu.Unlock()
			return Error("ALREADY_CONNECTED")
		}
		done := existing.delivery
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			return Error("INTERRUPTED")
		case <-done:
		}
		latest, err := s.Read(ctx)
		if ctx.Err() != nil {
			return Error("INTERRUPTED")
		}
		if err != nil || !sameTurn(first, latest) || !activeTurn(latest) {
			return Error("SESSION_CHANGED")
		}
		h.mu.Lock()
		h.prune(time.Now())
	}
	if ctx.Err() != nil {
		h.mu.Unlock()
		return Error("INTERRUPTED")
	}
	// A new local task may request notification before the old watcher polls.
	// Use the watcher's input identity: a steer may keep the same turn ID.
	if c := h.connections[key]; c != nil {
		if c != existing || !c.canYield() || sameTurn(c.current, first) {
			h.mu.Unlock()
			return Error("ALREADY_CONNECTED")
		}
		h.remove(key, "local_takeover")
	}
	g, reuse := h.grants[key]
	if reuse && (g.instance != first.Instance || g.project != first.Project || g.project == "" || g.Channel != h.channel.Name()) {
		delete(h.grants, key)
		reuse = false
	}
	early := h.early[key]
	if early != nil {
		delete(h.early, key)
		defer early.cancel()
		if reuse || r.Op != "connect" || !early.prompt.matches(first) {
			early.cancel()
			early = nil
		}
	}
	h.mu.Unlock()
	if ctx.Err() != nil {
		return Error("INTERRUPTED")
	}
	var approvedAt time.Time
	if early != nil {
		var problem *Result
		approvedAt, problem = early.wait(ctx)
		if problem != nil {
			return problem
		}
	}
	if reuse || early != nil {
		if !h.verify(ctx) {
			h.mu.Lock()
			defer h.mu.Unlock()
			// A cancelled identity lookup is not an account change. Only
			// genuine identity failures should stop the shared service.
			if ctx.Err() != nil {
				return Error("INTERRUPTED")
			}
			delete(h.grants, key)
			return Error("IDENTITY_UNVERIFIED")
		}
	} else if problem := h.approve(ctx, key, first.Project); problem != nil {
		return problem
	}
	if h.EnsureListening != nil {
		if problem := h.EnsureListening(ctx); problem != nil {
			return problem
		}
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
	if reuse {
		if h.grants[key].Ref != g.Ref || !time.Now().Before(g.ExpiresAt) {
			return Error("SESSION_CHANGED")
		}
	} else {
		start := time.Now().Round(0)
		if !approvedAt.IsZero() {
			start = approvedAt.Round(0)
			if !time.Now().Before(start.Add(h.AuthorizationTTL)) {
				return Error("SESSION_CHANGED")
			}
		}
		g = grant{project: first.Project, instance: first.Instance, SessionInfo: SessionInfo{
			Agent: r.Agent, Ref: randomID()[:12], Channel: h.channel.Name(), State: "authorized",
			Lifetime: Lifetime{AuthorizedAt: start, ExpiresAt: start.Add(h.AuthorizationTTL)},
		}}
		h.grants[key] = g
	}
	live, stop := context.WithDeadline(context.Background(), g.ExpiresAt)
	c := &connection{
		SessionInfo: g.SessionInfo, current: first,
		ctx: live, stop: stop, inbox: make(chan string, inboxLimit), seen: make(map[string]bool),
	}
	c.State = "running"
	h.connections[key] = c
	// The live connection now owns cancellation. A later request may wait
	// on its delivery without losing its own cancellation registration.
	delete(h.prompting, key)
	pending = false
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
	go h.watch(r, c, s)
	life := g.info(c, time.Now()).Lifetime
	res.Reused = reuse
	if reuse && h.Log != nil {
		h.Log("authorization", "reused", g.Ref, g.Agent, nil)
	}
	res.Agent, res.Ref, res.Lifetime = r.Agent, c.Ref, &life
	return res
}

func activeTurn(s agent.Snapshot) bool {
	return len(s.Queue) == 0 && s.Final == "" && (s.Status == "inProgress" || s.Status == "interrupted")
}

func sameTurn(a, b agent.Snapshot) bool {
	return a.Instance == b.Instance && a.Turn == b.Turn && a.Project == b.Project && slices.Equal(a.Inputs, b.Inputs)
}

func (h *Hub) sessions(now time.Time) []SessionInfo {
	rows := make([]SessionInfo, 0, len(h.grants))
	for key, g := range h.grants {
		rows = append(rows, g.info(h.connections[key], now))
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
	if reason != "idle_timeout" && reason != "local_takeover" {
		delete(h.grants, key)
		h.dropEarly(key)
		if cancel := h.prompting[key]; cancel != nil {
			cancel()
		}
	}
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
		if _, ok := h.grants[candidate]; !ok && h.prompting[candidate] == nil && h.early[candidate] == nil {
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
		for key := range h.early {
			h.dropEarly(key)
		}
		for key := range h.grants {
			h.remove(key, "disconnected")
		}
		for _, cancel := range h.prompting {
			cancel()
		}
	case r.Ref != "":
		for key, g := range h.grants {
			if g.Ref == r.Ref {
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
		if _, ok := h.grants[key]; !ok && h.prompting[key] == nil && h.early[key] == nil {
			return Error("UNKNOWN_SESSION")
		}
		h.remove(key, "disconnected")
	}
	return &Result{Status: "disconnected"}
}
func (h *Hub) prune(now time.Time) {
	for key, g := range h.grants {
		if !now.Before(g.ExpiresAt) {
			h.remove(key, "expired")
		} else if c := h.connections[key]; c != nil && c.IdleExpiresAt != nil && !now.Before(*c.IdleExpiresAt) {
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
