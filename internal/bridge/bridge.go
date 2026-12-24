// Package bridge coordinates one IM account. No Agent process or model is started.
package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Target struct{ Name, Department string }
type Candidate struct {
	Name       string `json:"name"`
	Department string `json:"department"`
}
type Receipt struct {
	ID, Chat string
	Image    bool // Confirmed inline image delivery for a file request.
}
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

type Diagnosis struct {
	Channel string          `json:"channel"`
	Bound   bool            `json:"bound"`
	Refresh bool            `json:"needs_refresh"`
	Checks  map[string]bool `json:"checks"`
}

type Request struct {
	File                                                              *File `json:"file,omitempty"`
	Ref                                                               string
	Renew, All                                                        bool
	Op, Via, Agent, Session, Project, To, Department, Text, ID, Grant string
	Timeout, Wait                                                     time.Duration
	Proof                                                             []byte `json:"proof,omitempty"`
}

const reconnectGrace = 30 * time.Second

// AskSelfOnly is returned before approval or delivery when a caller tries
// to override the locally bound recipient of an interactive request.
const AskSelfOnly = "ASK_SELF_ONLY"

type Stats struct {
	Uptime             int64 `json:"uptime_seconds"`
	AuthorizedSessions int   `json:"authorized_sessions"`
	Waiting            int   `json:"pending_requests"`
}

// Diagnostic carries only sanitized, request-local metadata to the service log.
// Never expose upstream errors in socket responses or command output.
type Diagnostic struct {
	Stage, Reason       string
	APICode             int
	APIMessage, TraceID string
}

type Result struct {
	Diagnostic   *Diagnostic `json:"-"`
	ImageSent    bool        `json:"image_sent,omitempty"`
	FileSent     bool        `json:"file_sent,omitempty"`
	MaxFileBytes int         `json:"max_file_bytes,omitempty"`
	*Stats
	Message string `json:"message,omitempty"`
	*Lifetime
	Ref              string        `json:"ref,omitempty"`
	Sessions         []SessionInfo `json:"sessions,omitempty"`
	Channel          string        `json:"channel,omitempty"`
	Listening        bool          `json:"listening,omitempty"`
	AuthorizationTTL string        `json:"authorization_ttl,omitempty"`
	Grant            string        `json:"grant_id,omitempty"`
	NotificationOnly bool          `json:"notification_only,omitempty"`
	RequestScoped    bool          `json:"request_scoped,omitempty"`
	ReconnectSeconds int           `json:"reconnect_seconds,omitempty"`
	Authorized       *bool         `json:"ask_authorized,omitempty"`
	Demo             bool          `json:"demo,omitempty"`
	Status           string        `json:"status"`
	ID               string        `json:"request_id,omitempty"`
	Content          string        `json:"content,omitempty"`
	Code             string        `json:"code,omitempty"`
	Candidates       []Candidate   `json:"candidates,omitempty"`
	Session          string        `json:"session,omitempty"`
	Agent            string        `json:"agent,omitempty"`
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
	fileSent, imageSent bool
	authLimited         bool
	early               []Event
	id, session, agent  string
	receipt             Receipt
	until               time.Time
	state, reply        string
	changed             chan struct{}
	waiters             int
	reconnectBy         time.Time
	timer               *time.Timer
	abort               context.CancelFunc
	log                 LogEvent
}

func (p *pending) set(state string) {
	p.state = state
	if p.log != nil {
		p.log("request", state, p.id, p.agent, nil)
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
func (p *pending) result() *Result {
	if p.state == "auth_expired" {
		return &Result{Status: "error", Code: "AUTH_EXPIRED", ID: p.id, FileSent: p.fileSent, ImageSent: p.imageSent}
	}
	return &Result{Status: p.state, ID: p.id, FileSent: p.fileSent, ImageSent: p.imageSent}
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

// LogEvent receives fixed event names, states and optional sanitized diagnostics.
type LogEvent func(event, state, id, agent string, detail *Diagnostic)

type Hub struct {
	started          time.Time
	AuthorizationTTL time.Duration // set before serving requests
	Listening        atomic.Bool
	Log              LogEvent // set before serving requests
	approve          ApproveAsk
	prompting        map[string]context.CancelFunc
	channel          Channel
	owner            string
	demo             bool
	mu               sync.Mutex
	grants           map[string]authorization
	requests         map[string]*pending
	seen             map[string]time.Time
}

func New(ch Channel, owner string, demo bool, approve ApproveAsk) *Hub {
	return &Hub{started: time.Now(), channel: ch, owner: owner, demo: demo, approve: approve,
		prompting: make(map[string]context.CancelFunc),
		grants:    make(map[string]authorization), AuthorizationTTL: DefaultAuthorizationTTL,
		requests: make(map[string]*pending), seen: make(map[string]time.Time)}
}

var AgentName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func (r Request) scope() string { return r.Agent + "/" + r.Session }

var SessionName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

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
	h.expireGrants(now)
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
		if result != nil {
			result.Demo = h.demo
			result.Channel = h.channel.Name()
		}
	}()
	if r.File != nil && r.Op != "ask" && r.Op != "send" {
		return Error("INVALID_FILE")
	}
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
	now := time.Now()
	h.expireGrants(now)
	switch r.Op {
	case "sessions":
		return &Result{Status: "running", Sessions: h.sessions(now)}
	case "status":
		g, allowed := h.grants[r.scope()]
		res := &Result{
			Status: "running", MaxFileBytes: h.maxFileBytes(), Channel: h.channel.Name(), Listening: h.Listening.Load(),
			AuthorizationTTL: h.AuthorizationTTL.String(), Authorized: &allowed,
			Agent: r.Agent, Session: r.Session, RequestScoped: true,
			ReconnectSeconds: int(reconnectGrace / time.Second),
		}
		res.Stats = &Stats{Uptime: int64(now.Sub(h.started) / time.Second), AuthorizedSessions: len(h.grants)}
		for _, n := range h.waiting(now) {
			res.Waiting += n
		}
		if allowed {
			life := g.lifetime(now)
			res.Lifetime = &life
			res.Ref = g.ref
		}
		return res
	case "authorize":
		return h.authorize(ctx, r)
	case "revoke":
		if r.Ref != "" {
			if r.Session != "default" || r.All || r.Grant != "" {
				return Error("INVALID_REVOCATION")
			}
			return h.revokeRef(r.Ref)
		}
		if r.All {
			if r.Grant != "" || r.Session != "default" {
				return Error("INVALID_REVOCATION")
			}
			h.revoke("")
			return &Result{Status: "revoked"}
		}
		if r.Grant != "" {
			g := h.grants[r.Grant]
			if r.Session != "default" || g.kind != "once" || g.agent != r.Agent {
				return Error("UNKNOWN_GRANT")
			}
			h.removeGrant(r.Grant, "revoked")
			return &Result{Status: "revoked"}
		}
		if r.Session == "default" {
			return Error("SESSION_REQUIRED")
		}
		h.revoke(r.scope())
		return &Result{Status: "revoked"}
	case "ask", "send":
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
			if end, interactive := h.takeApproval(r); interactive {
				// Both deadlines include time the machine spends asleep.
				p = &pending{
					id: id, session: r.scope(), agent: r.Agent, until: time.Now().Round(0).Add(r.Timeout),
					state: "waiting", changed: make(chan struct{}), log: h.Log,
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
			ctx, p.abort = context.WithCancel(ctx)
			defer func() { p.abort(); p.abort = nil; p.early = nil }()
		}
		receipt, problem := h.deliverOutbound(ctx, target, r, id, p)
		if problem != nil {
			if p != nil {
				if p.state == "cancelled" {
					return p.result()
				}
				problem.FileSent, problem.ImageSent = p.fileSent, p.imageSent
				delete(h.requests, id)
			}
			return problem
		}
		if p == nil {
			return &Result{Status: "sent", FileSent: r.File != nil, ImageSent: receipt.Image, NotificationOnly: r.Op == "ask"}
		}
		if receipt.ID == "" || receipt.Chat == "" {
			delete(h.requests, id)
			return &Result{Status: "error", Code: "SEND_UNCONFIRMED", FileSent: p.fileSent, ImageSent: p.imageSent}
		}
		p.receipt = receipt

		if ctx.Err() != nil && p.active() {
			p.set("cancelled")
		}
		p.expire(time.Now())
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
	case "wait", "cancel":
		if r.Op == "cancel" && r.ID == "" {
			if r.Session == "default" {
				return Error("REQUEST_ID_REQUIRED")
			}
			return h.cancelSingle(r.scope())
		}
		p := h.requests[r.ID]
		if p != nil && p.session == r.scope() {
			p.expire(time.Now())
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
			verifyCtx, cancel := context.WithDeadline(ctx, p.until)
			err := verifier.Verify(verifyCtx)
			cancel()
			h.mu.Lock()
			p.expire(time.Now())
			if !p.active() {
				return p.result()
			}
			if ctx.Err() != nil {
				return Error("INTERRUPTED")
			}
			if err != nil {
				return Error("IDENTITY_UNVERIFIED")
			}
		}
		p.expire(time.Now())
		res := p.result()
		res.Content = p.reply
		if p.state == "replied" {
			p.set("consumed")
		}
		return res
	default:
		return Error("UNKNOWN_COMMAND")
	}
}
