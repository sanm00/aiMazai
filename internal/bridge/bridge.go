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
	Op, Via, Session, To, Department, Text, ID string
	Timeout, Wait                              time.Duration
}
type Result struct {
	Demo       bool        `json:"demo,omitempty"`
	Status     string      `json:"status"`
	ID         string      `json:"request_id,omitempty"`
	Content    string      `json:"content,omitempty"`
	Code       string      `json:"code,omitempty"`
	Candidates []Candidate `json:"candidates,omitempty"`
	Session    string      `json:"session,omitempty"`
}

func Error(code string) *Result { return &Result{Status: "error", Code: code} }
func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "req_" + hex.EncodeToString(b[:])
}

type pending struct {
	id, session  string
	receipt      Receipt
	until        time.Time
	state, reply string
	changed      chan struct{}
}

func (p *pending) set(state string) {
	p.state = state
	if state != "replied" {
		p.reply = ""
	}
	close(p.changed)
	p.changed = make(chan struct{})
}
func (p *pending) active() bool { return p.state == "waiting" || p.state == "replied" }
func (p *pending) expire(now time.Time) {
	if p.active() && !now.Before(p.until) {
		p.set("expired")
	}
}

type Hub struct {
	channel  Channel
	owner    string
	demo     bool
	mu       sync.Mutex
	delivery sync.Mutex // gate incoming events only while an ask is getting its parent ID
	enabled  map[string]map[string]context.CancelFunc
	requests map[string]*pending
	seen     map[string]time.Time
}

func New(ch Channel, owner string, demo bool) *Hub {
	return &Hub{channel: ch, owner: owner, demo: demo, enabled: map[string]map[string]context.CancelFunc{}, requests: map[string]*pending{}, seen: map[string]time.Time{}}
}

var SessionName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,127}$`)

func (h *Hub) Authorize(session string, on bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if on {
		if h.enabled[session] == nil {
			h.enabled[session] = map[string]context.CancelFunc{}
		}
		return
	}
	for _, cancel := range h.enabled[session] {
		cancel()
	}
	delete(h.enabled, session)
	h.cancelSession(session)
}
func (h *Hub) cancelSession(session string) {
	for _, p := range h.requests {
		if p.session == session && p.active() {
			if cancel := h.enabled[session][p.id]; cancel != nil {
				cancel()
			}
			p.set("cancelled")
		}
	}
}
func (h *Hub) Prune(now time.Time) {
	h.mu.Lock()
	defer h.mu.Unlock()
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
	h.delivery.Lock()
	defer h.delivery.Unlock()
	h.mu.Lock()
	defer h.mu.Unlock()
	now := time.Now()
	if _, dup := h.seen[e.ID]; dup {
		return
	}
	for _, p := range h.requests {
		if p.receipt.ID != e.Parent || p.receipt.Chat != e.Chat {
			continue
		}
		p.expire(now)
		if p.state != "waiting" {
			return
		}
		h.seen[e.ID] = now.Add(25 * time.Hour)
		p.reply = e.Text
		p.set("replied")
		return
	}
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
	if !SessionName.MatchString(r.Session) {
		return Error("INVALID_SESSION")
	}
	if r.Op == "ask" {
		h.delivery.Lock()
		defer h.delivery.Unlock()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if ctx.Err() != nil {
		return Error("INTERRUPTED")
	}
	if !h.demo && (r.Session == "default" || h.enabled[r.Session] == nil) {
		return &Result{Status: "error", Code: "SESSION_NOT_ALLOWED", Session: r.Session}
	}
	switch r.Op {
	case "ask", "send":
		if len(r.Text) > 16384 || strings.TrimSpace(r.Text) == "" {
			return Error("INVALID_TEXT")
		}
		if r.Op == "ask" {
			if _, ok := h.channel.(Subscriber); !ok {
				return Error("ASK_UNSUPPORTED")
			}
			if r.Timeout <= 0 || r.Timeout > 24*time.Hour || r.To != "" || r.Department != "" {
				return Error("INVALID_ASK")
			}
			r.To = "me"
		}
		if strings.TrimSpace(r.To) == "" || len(r.To) > 200 || len(r.Department) > 300 || (r.Department != "" && r.To == "me") {
			return Error("INVALID_RECIPIENT")
		}
		id := NewID()
		target := Target{r.To, r.Department}
		var p *pending
		if r.Op == "ask" {
			h.cancelSession(r.Session)
			p = &pending{id: id, session: r.Session, until: time.Now().Add(r.Timeout), state: "waiting", changed: make(chan struct{})}
			h.requests[id] = p
		}
		// Revocation also interrupts a lookup or a send still in progress.
		if active := h.enabled[r.Session]; active != nil {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			active[id] = cancel
			defer func() { cancel(); delete(active, id) }()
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
			return &Result{Status: "sent"}
		}
		if receipt.ID == "" || receipt.Chat == "" {
			delete(h.requests, id)
			return Error("SEND_UNCONFIRMED")
		}
		p.receipt = receipt
		p.expire(time.Now())
		return &Result{Status: p.state, ID: id}
	case "wait", "cancel":
		if r.Op == "cancel" && r.ID == "" {
			h.cancelSession(r.Session)
			return &Result{Status: "cancelled"}
		}
		p := h.requests[r.ID]
		if p == nil || p.session != r.Session {
			return Error("UNKNOWN_REQUEST")
		}
		p.expire(time.Now())
		if r.Op == "cancel" {
			if p.active() {
				p.set("cancelled")
			}
			return &Result{Status: p.state, ID: p.id}
		}
		if r.Wait < 0 || r.Wait > 24*time.Hour {
			return Error("INVALID_WAIT")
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
