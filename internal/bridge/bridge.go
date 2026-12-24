// Package bridge coordinates one IM account. No Agent process or model is started.
package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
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
// A confirmed send requires both receipt fields. If a message may have been
// published but confirmation is missing, return SEND_UNCONFIRMED.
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
	Ended        bool        `json:"ended,omitempty"`
	Delivery     string      `json:"delivery,omitempty"`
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
	Deadline         *time.Time    `json:"deadline,omitempty"`
	ReconnectUntil   *time.Time    `json:"reconnect_until,omitempty"`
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

// The @ prefix cannot occur in an Agent name, so a named session can
// never collide with a temporary conversation in the same account.
func (r Request) scope() string {
	if r.Grant != "" {
		return "@" + r.Agent + "/" + r.Grant
	}
	return r.Agent + "/" + r.Session
}

var SessionName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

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
	if r.Grant != "" && (r.Session != "default" || r.Op == "send") {
		return Error("INVALID_ARGUMENT")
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
		// Expiring a disconnected request can close its conversation grant.
		counts := h.waiting(now)
		g, allowed := h.grants[r.scope()]
		res := &Result{
			Status: "running", MaxFileBytes: h.maxFileBytes(), Channel: h.channel.Name(), Listening: h.Listening.Load(),
			AuthorizationTTL: h.AuthorizationTTL.String(), Authorized: &allowed,
			Agent: r.Agent, Session: r.Session, RequestScoped: true,
			ReconnectSeconds: int(reconnectGrace / time.Second),
		}
		res.Stats = &Stats{Uptime: int64(now.Sub(h.started) / time.Second), AuthorizedSessions: len(h.grants)}
		for _, n := range counts {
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
			if _, ok := h.grants[r.scope()]; !ok {
				return Error("UNKNOWN_GRANT")
			}
		} else if r.Session == "default" {
			return Error("SESSION_REQUIRED")
		}
		h.revoke(r.scope())
		return &Result{Status: "revoked"}
	case "ask", "send":
		return h.send(ctx, r)
	case "wait", "cancel", "request_status":
		return h.resume(ctx, r)
	default:
		return Error("UNKNOWN_COMMAND")
	}
}
