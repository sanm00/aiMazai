// Package bridge coordinates one IM account. No Agent process or model is started.
package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"time"
)

type Target struct{ Name, Department string }
type Candidate struct {
	Name       string `json:"name"`
	Department string `json:"department"`
}
type Receipt struct{ ID, Chat string }
type Event struct{ ID, Chat, Parent, Sender, Text string }

// Channels resolve recipients internally. The transport calls ready only after
// subscription succeeds. An adapter that only sends can omit Subscriber.
type Channel interface {
	Name() string
	Send(context.Context, Target, string, string) (Receipt, *Result)
}
type Subscriber interface {
	Listen(ctx context.Context, ready func(), receive func(Event)) error
}

// IdentityVerifier lets an adapter recheck its local account before handing
// a buffered reply to a waiter. Cancellation must remain possible meanwhile.
type IdentityVerifier interface{ Verify(context.Context) error }

type Request struct {
	Op, Via, Agent, Session, Project, To, Department, Text, ID, Grant string
	Timeout, Wait                                                     time.Duration
	Proof                                                             []byte `json:"proof,omitempty"`
}

const reconnectGrace = 30 * time.Second

// AskSelfOnly is returned before approval or delivery when a caller tries
// to override the locally bound recipient of an interactive request.
const AskSelfOnly = "ASK_SELF_ONLY"

type Result struct {
	Grant            string      `json:"grant_id,omitempty"`
	NotificationOnly bool        `json:"notification_only,omitempty"`
	RequestScoped    bool        `json:"request_scoped,omitempty"`
	ReconnectSeconds int         `json:"reconnect_seconds,omitempty"`
	Authorized       *bool       `json:"ask_authorized,omitempty"`
	Demo             bool        `json:"demo,omitempty"`
	Status           string      `json:"status"`
	ID               string      `json:"request_id,omitempty"`
	Content          string      `json:"content,omitempty"`
	Code             string      `json:"code,omitempty"`
	Candidates       []Candidate `json:"candidates,omitempty"`
	Session          string      `json:"session,omitempty"`
	Agent            string      `json:"agent,omitempty"`
}

func Error(code string) *Result { return &Result{Status: "error", Code: code} }
func NewID() string             { return "req_" + randomID() }

func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

type pending struct {
	early              []Event
	id, session, agent string
	receipt            Receipt
	until              time.Time
	state, reply       string
	changed            chan struct{}
	waiters            int
	reconnectBy        time.Time
	timer              *time.Timer
	abort              context.CancelFunc
	log                LogEvent
}

func (p *pending) set(state string) {
	p.state = state
	if p.log != nil {
		p.log("request", state, p.id, p.agent)
	}
	if !p.active() {
		p.clearGrace()
	}
	if state != "replied" {
		p.reply = ""
	}
	close(p.changed)
	p.changed = make(chan struct{})
}
func (p *pending) active() bool { return p.state == "waiting" || p.state == "replied" }
func (p *pending) expire(now time.Time) {
	if !p.active() {
		return
	}
	if !now.Before(p.until) {
		p.set("expired")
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
	p.reconnectBy = time.Now().Add(reconnectGrace)
	deadline := p.reconnectBy
	if p.until.Before(deadline) {
		deadline = p.until
	}
	p.timer = time.AfterFunc(time.Until(deadline), func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		// A previously scheduled timer may already have fired during reconnect.
		p.expire(time.Now())
	})
}

// ApproveAsk is provided only by the local service. A nil result means
// explicit approval and a ready reply subscription.
type ApproveAsk func(ctx context.Context, session, project string) *Result

// LogEvent receives only fixed event names, states and a local identifier.
type LogEvent func(event, state, id, agent string)

type singleGrant struct {
	agent string
	until time.Time
}

type Hub struct {
	Log       LogEvent // set before serving requests
	approve   ApproveAsk
	prompting map[string]context.CancelFunc
	channel   Channel
	owner     string
	demo      bool
	mu        sync.Mutex
	enabled   map[string]bool
	single    map[string]singleGrant
	requests  map[string]*pending
	seen      map[string]time.Time
}

func New(ch Channel, owner string, demo bool, approve ApproveAsk) *Hub {
	return &Hub{channel: ch, owner: owner, demo: demo, approve: approve,
		prompting: make(map[string]context.CancelFunc),
		enabled:   make(map[string]bool),
		single:    make(map[string]singleGrant),
		requests:  make(map[string]*pending), seen: make(map[string]time.Time)}
}

var AgentName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func (r Request) scope() string { return r.Agent + "/" + r.Session }

var SessionName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

func (h *Hub) revoke(session string) {
	if abort := h.prompting[session]; abort != nil {
		abort()
	}
	for _, p := range h.requests {
		if p.session == session {
			p.cancel()
		}
	}
	delete(h.enabled, session)
}

// Called with mu held. Never block cancellation or other sessions on the GUI.
func (h *Hub) authorize(ctx context.Context, r Request) *Result {
	if r.To != "" || r.Department != "" || r.Text != "" || r.Grant != "" {
		return Error("INVALID_AUTHORIZATION")
	}
	if _, ok := h.channel.(Subscriber); !ok {
		return Error("ASK_UNSUPPORTED")
	}
	if h.demo || h.enabled[r.scope()] {
		return &Result{Status: "authorized"}
	}
	// Anonymous approvals are scoped to this invocation. Never create a
	// reusable "default" grant, even while another dialog is open.
	anonymous := r.Session == "default"
	if h.approve == nil {
		return Error("ASK_PROMPT_UNAVAILABLE")
	}
	if !anonymous && h.prompting[r.scope()] != nil {
		return Error("ASK_IN_PROGRESS")
	}
	promptCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	label := r.Agent + " / " + r.Session
	var grant string
	if anonymous {
		grant = randomID()
		label = "一次性请求 " + r.Agent + " / " + grant[:8]
	} else {
		h.prompting[r.scope()] = cancel
	}
	h.mu.Unlock()
	problem := h.approve(promptCtx, label, r.Project)
	h.mu.Lock()
	if !anonymous {
		delete(h.prompting, r.scope())
	}
	if promptCtx.Err() != nil {
		return &Result{Status: "cancelled"}
	}
	if problem != nil {
		return problem
	}
	result := &Result{Status: "authorized"}
	if anonymous {
		result.Grant = "grant_" + grant
		h.single[result.Grant] = singleGrant{r.Agent, time.Now().Add(24 * time.Hour)}
	} else {
		h.enabled[r.scope()] = true
	}
	return result
}

// Check and consume a one-shot grant under the same lock as request creation.
// A missing or expired grant cannot create a reply route.
func (h *Hub) takeApproval(r Request) bool {
	if h.demo {
		return true
	}
	if r.Session != "default" {
		return r.Grant == "" && h.enabled[r.scope()]
	}
	g, ok := h.single[r.Grant]
	if !ok || g.agent != r.Agent {
		return false
	}
	delete(h.single, r.Grant)
	return time.Now().Before(g.until)
}

func (p *pending) cancel() {
	if p.active() {
		if p.abort != nil {
			p.abort()
		}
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

func (h *Hub) Prune(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for key, g := range h.single {
		if !now.Before(g.until) {
			delete(h.single, key)
		}
	}
	for k, t := range h.seen {
		if now.After(t) {
			delete(h.seen, k)
		}
	}
	for id, p := range h.requests {
		p.expire(now)
		if now.After(p.until.Add(time.Hour)) {
			delete(h.requests, id)
		}
	}
}

func (h *Hub) Receive(e Event) {
	if e.Sender != h.owner || e.Sender == "" || e.ID == "" || e.Parent == "" || e.Chat == "" || len(e.Text) > 16384 || strings.TrimSpace(e.Text) == "" {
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
		if p.abort != nil && p.state == "waiting" && len(p.early) < 32 {
			p.early = append(p.early, e)
		}
	}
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

func (h *Hub) Do(ctx context.Context, r Request) (result *Result) {
	defer func() {
		if h.demo && result != nil {
			result.Demo = true
		}
	}()
	if r.Via != "" && r.Via != h.channel.Name() {
		return Error("CHANNEL_UNAVAILABLE")
	}
	if r.Agent == "" {
		r.Agent = "unknown"
	}
	if !AgentName.MatchString(r.Agent) {
		return Error("INVALID_AGENT")
	}
	if r.Session == "" || r.Op == "send" {
		r.Session = "default"
	}
	if !SessionName.MatchString(r.Session) {
		return Error("INVALID_SESSION")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil {
		return Error("INTERRUPTED")
	}
	switch r.Op {
	case "status":
		allowed := h.enabled[r.scope()]
		return &Result{Status: "running", RequestScoped: true, Agent: r.Agent, Session: r.Session, Authorized: &allowed, ReconnectSeconds: int(reconnectGrace / time.Second)}
	case "authorize":
		return h.authorize(ctx, r)
	case "revoke":
		if r.Grant != "" {
			if r.Session != "default" || h.single[r.Grant].agent != r.Agent {
				return Error("UNKNOWN_GRANT")
			}
			delete(h.single, r.Grant)
			return &Result{Status: "revoked"}
		}
		if r.Session == "default" {
			return Error("SESSION_REQUIRED")
		}
		h.revoke(r.scope())
		return &Result{Status: "revoked"}
	case "ask", "send":
		if len(r.Text) > 16384 || strings.TrimSpace(r.Text) == "" {
			return Error("INVALID_TEXT")
		}
		id := NewID()
		if h.Log != nil {
			h.Log(r.Op, "start", id, r.Agent)
			defer func() {
				if result != nil {
					state := result.Status
					if result.NotificationOnly {
						state = "notification_only"
					}
					if result.Code != "" {
						state = result.Code
					}
					h.Log(r.Op, state, id, r.Agent)
				}
			}()
		}
		var target Target
		interactive := false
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
			interactive = h.takeApproval(r)
			if interactive {
				r.Text += "\n\n请引用本条消息回复下一步。"
			} else {
				r.Text += "\n\n仅通知：远程交互未授权或已失效，回复不会交给 Agent。"
			}
			target = Target{Name: "me"}
		} else {
			if strings.TrimSpace(r.To) == "" || len(r.To) > 200 || len(r.Department) > 300 || (r.Department != "" && r.To == "me") {
				return Error("INVALID_RECIPIENT")
			}
			target = Target{Name: r.To, Department: r.Department}
		}
		var p *pending
		if interactive {
			p = &pending{id: id, session: r.scope(), agent: r.Agent, until: time.Now().Add(r.Timeout), state: "waiting", changed: make(chan struct{}), log: h.Log}
			h.requests[id] = p
			ctx, p.abort = context.WithCancel(ctx)
			defer func() { p.abort(); p.abort = nil; p.early = nil }()
		}
		h.mu.Unlock()
		receipt, problem := h.channel.Send(ctx, target, r.Text, id)
		h.mu.Lock()
		if problem != nil {
			if p != nil && p.state == "cancelled" {
				return &Result{Status: "cancelled", ID: id}
			}
			delete(h.requests, id)
			return problem
		}
		if p == nil {
			return &Result{Status: "sent", NotificationOnly: r.Op == "ask"}
		}
		if receipt.ID == "" || receipt.Chat == "" {
			delete(h.requests, id)
			return Error("SEND_UNCONFIRMED")
		}
		p.receipt = receipt

		if ctx.Err() != nil && p.active() {
			p.set("cancelled")
		}
		p.expire(time.Now())
		h.allowReconnect(p)
		// Return a receipt even for an early reply. The wait operation
		// still performs identity verification and single-use delivery.
		receiptResult := &Result{Status: p.state, ID: id}
		for _, e := range p.early {
			if e.Chat == receipt.Chat && e.Parent == receipt.ID {
				h.deliver(p, e)
			}
		}
		return receiptResult
	case "wait", "cancel":
		if r.Op == "cancel" && r.ID == "" {
			if r.Session == "default" {
				return Error("REQUEST_ID_REQUIRED")
			}
			return h.cancelSingle(r.scope())
		}
		if !h.demo && r.Op == "wait" && r.Session != "default" && !h.enabled[r.scope()] {
			return Error("SESSION_NOT_ALLOWED")
		}
		p := h.requests[r.ID]
		if p == nil || p.session != r.scope() {
			return Error("UNKNOWN_REQUEST")
		}
		p.expire(time.Now())
		if r.Op == "cancel" {
			p.cancel()
			return &Result{Status: p.state, ID: p.id}
		}
		if r.Wait < 0 || r.Wait > 24*time.Hour {
			return Error("INVALID_WAIT")
		}
		// Only a blocking wait owns the request. A zero-duration poll never
		// postpones cleanup. Keep ownership through the identity check.
		if p.active() && r.Wait > 0 {
			p.clearGrace()
			p.waiters++
			defer func() {
				p.waiters--
				h.allowReconnect(p)
			}()
		}
		if p.state == "waiting" && r.Wait > 0 {
			changed := p.changed
			timer := time.NewTimer(min(r.Wait, time.Until(p.until)))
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
		if verifier, ok := h.channel.(IdentityVerifier); ok && p.state == "replied" {
			h.mu.Unlock()
			err := verifier.Verify(ctx)
			h.mu.Lock()
			if ctx.Err() != nil {
				return Error("INTERRUPTED")
			}
			if err != nil {
				return Error("IDENTITY_UNVERIFIED")
			}
			p.expire(time.Now())
		}
		res := &Result{Status: p.state, ID: p.id, Content: p.reply}
		if p.state == "replied" {
			p.set("consumed")
		}
		return res
	default:
		return Error("UNKNOWN_COMMAND")
	}
}
