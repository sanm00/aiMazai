// Package bridge coordinates one IM account. Agent and IM adapters are independent.
package bridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"mazai/internal/agent"
)

type Target struct {
	Name, Department, Group string
	Mentions                []string
	OneWay                  bool
}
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

type GroupChannel interface{ SupportsGroups() bool }
type Subscriber interface {
	Listen(ctx context.Context, ready func(), receive func(Event)) error
}

type IdentityVerifier interface{ Verify(context.Context) error }

type Diagnosis struct {
	Channel string          `json:"channel"`
	Bound   bool            `json:"bound"`
	Refresh bool            `json:"needs_refresh"`
	Checks  map[string]bool `json:"checks"`
}

type Request struct {
	Early                                                     *Prompt  `json:"early,omitempty"`
	Mentions                                                  []string `json:"mentions,omitempty"`
	AgentBinDir                                               string   `json:"agent_bin_dir,omitempty"`
	File                                                      *File    `json:"file,omitempty"`
	Ref, Op, Via, Agent, Session, To, Department, Group, Text string
	All, OneWay                                               bool
}

// A direct recipient may resolve to the owner by name or email.
func (r Request) MayConnect() bool {
	return r.Op == "connect" || r.Op == "send" && r.Group == "" && !r.OneWay
}

const Protocol = 6

type Stats struct {
	Uptime             int64 `json:"uptime_seconds"`
	AuthorizedSessions int   `json:"authorized_sessions"`
	Protocol           int   `json:"protocol"`
}

// Diagnostic carries only sanitized, request-local metadata to the service log.
// Never expose upstream errors in socket responses or command output.
type Diagnostic struct {
	Stage, Reason       string
	APICode             int
	APIMessage, TraceID string
}

type Result struct {
	Delivery     string      `json:"delivery,omitempty"`
	Diagnostic   *Diagnostic `json:"-"`
	ImageSent    bool        `json:"image_sent,omitempty"`
	FileSent     bool        `json:"file_sent,omitempty"`
	MaxFileBytes int         `json:"max_file_bytes,omitempty"`
	*Stats
	Message string `json:"message,omitempty"`
	*Lifetime
	Ref               string        `json:"ref,omitempty"`
	Sessions          []SessionInfo `json:"sessions,omitempty"`
	Channel           string        `json:"channel,omitempty"`
	Listening         bool          `json:"listening,omitempty"`
	AuthorizationTTL  string        `json:"authorization_ttl,omitempty"`
	IdleTimeout       string        `json:"idle_timeout,omitempty"`
	Authorized        *bool         `json:"connected,omitempty"`
	SessionAuthorized bool          `json:"authorized,omitempty"`
	Reused            bool          `json:"reused,omitempty"`
	Demo              bool          `json:"demo,omitempty"`
	Status            string        `json:"status"`
	Code              string        `json:"code,omitempty"`
	Candidates        []Candidate   `json:"candidates,omitempty"`

	Agent string `json:"agent,omitempty"`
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

type Approve func(ctx context.Context, session, project string) *Result

// LogEvent receives fixed event names, states and optional sanitized diagnostics.
type LogEvent func(event, state, id, agent string, detail *Diagnostic)

type Hub struct {
	started          time.Time
	AuthorizationTTL time.Duration // set before serving requests
	IdleTimeout      time.Duration
	Listening        atomic.Bool
	EnsureListening  func(context.Context) *Result
	Log              LogEvent // set before serving requests
	approve          Approve
	early            map[string]*earlyApproval
	prompting        map[string]context.CancelFunc
	channel          Channel
	owner            string
	demo             bool
	mu               sync.Mutex
	Agents           map[string]agent.Adapter
	grants           map[string]grant
	connections      map[string]*connection
	poll             time.Duration
	closed           bool
	workers          sync.WaitGroup
}

func New(ch Channel, owner string, demo bool, approve Approve) *Hub {
	return &Hub{started: time.Now(), channel: ch, owner: owner, demo: demo, approve: approve,
		early: make(map[string]*earlyApproval), prompting: make(map[string]context.CancelFunc), grants: make(map[string]grant), connections: make(map[string]*connection),
		AuthorizationTTL: DefaultAuthorizationTTL, IdleTimeout: 30 * time.Minute, poll: 2 * time.Second}
}

var AgentName = regexp.MustCompile("^[a-z][a-z0-9_-]{0,31}$")
var SessionName = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$")

func (r Request) scope() string { return r.Agent + "/" + r.Session }

func (h *Hub) Do(ctx context.Context, r Request) (result *Result) {
	defer func() { result.Demo = h.demo; result.Channel = h.channel.Name() }()
	if ctx.Err() != nil {
		return Error("INTERRUPTED")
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
	if r.Early != nil && r.Op != "prepare" {
		return Error("INVALID_ARGUMENT")
	}
	if len(r.Mentions) > 0 && !r.ValidMentions() {
		return Error("INVALID_MENTION")
	}
	if r.Op == "send" {
		if r.All || r.Ref != "" || r.Group != "" && r.To != "" {
			return Error("INVALID_ARGUMENT")
		}
		if r.To != "me" || r.OneWay {
			_, result = h.send(ctx, r)
			// A directory alias may identify the owner. Resolve before any upload.
			if result.Code != "SELF_RECIPIENT" || !r.MayConnect() {
				return result
			}
			r.To, r.Department = "me", ""
		}
		if r.Department != "" || r.File == nil && r.Text == "" {
			return Error("INVALID_ARGUMENT")
		}
		return h.connect(ctx, r)
	}
	if r.OneWay || r.To != "" || r.Department != "" || r.Group != "" || r.File != nil || r.Text != "" {
		return Error("INVALID_ARGUMENT")
	}
	if (r.All || r.Ref != "") && (r.Op != "disconnect" || r.All && r.Ref != "" || r.Session != "" && r.Session != "default") {
		return Error("INVALID_ARGUMENT")
	}
	if r.Op == "prepare" {
		return h.prepare(r)
	}
	if r.Op == "connect" {
		return h.connect(ctx, r)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	h.prune(now)
	switch r.Op {
	case "disconnect":
		return h.disconnect(r)
	case "sessions":
		return &Result{Status: "running", Sessions: h.sessions(now), Stats: &Stats{Protocol: Protocol}}
	case "status":
		key, problem := h.sessionKey(r)
		if problem != nil {
			return problem
		}
		c, ok := h.connections[key]
		res := &Result{Status: "running", Agent: r.Agent, Authorized: &ok, Listening: h.Listening.Load(),
			AuthorizationTTL: h.AuthorizationTTL.String(), IdleTimeout: h.IdleTimeout.String(), MaxFileBytes: h.maxFileBytes(),
			Stats: &Stats{Uptime: int64(now.Sub(h.started) / time.Second), AuthorizedSessions: len(h.grants), Protocol: Protocol}}
		if g, granted := h.grants[key]; granted {
			info := g.info(c, now)
			res.Agent, res.Ref = info.Agent, info.Ref
			res.SessionAuthorized, res.Lifetime = true, &info.Lifetime
		}
		return res
	default:
		return Error("UNKNOWN_COMMAND")
	}
}
