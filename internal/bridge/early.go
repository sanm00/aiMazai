package bridge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"mazai/internal/agent"
)

// Prompt identifies a native input, not an authorization. Codex supplies a
// turn before it commits the prompt. DSH supplies an inbox ID before a turn
// exists. Neither the original prompt nor the user's answer goes to disk.
type Prompt struct {
	Project, Turn, Instance, Message, Digest string
}

func PromptDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

func (p Prompt) valid(host string) bool {
	if !filepath.IsAbs(p.Project) || len(p.Project) > 255 ||
		strings.IndexFunc(p.Project, func(r rune) bool { return !unicode.IsPrint(r) }) >= 0 {
		return false
	}
	if b, err := hex.DecodeString(p.Digest); err != nil || len(b) != sha256.Size {
		return false
	}
	switch host {
	case "codex":
		return SessionName.MatchString(p.Turn) && p.Message == "" && p.Instance == ""
	case "deepseek":
		return SessionName.MatchString(p.Instance) && SessionName.MatchString(p.Message) && p.Turn == ""
	}
	return false
}

func (p Prompt) matches(s agent.Snapshot) bool {
	if p.Project != s.Project || p.Instance != s.Instance || len(s.Inputs) == 0 {
		return false
	}
	last := s.Inputs[len(s.Inputs)-1]
	if p.Message != "" {
		return last.ClientID == "local:"+p.Message && last.Text == p.Digest
	}
	if p.Turn != s.Turn || last.Text == "" || p.Digest != PromptDigest(last.Text) {
		return false
	}
	// Hook payloads have no per-steer ID. Don't transfer an earlier
	// decision to identical text repeated within a single turn.
	for _, in := range s.Inputs[:len(s.Inputs)-1] {
		if in.Text == last.Text {
			return false
		}
	}
	return true
}

type earlyApproval struct {
	prompt   Prompt
	cancel   context.CancelFunc
	done     chan struct{}
	problem  *Result
	answered time.Time
}

// Never start listening, create a grant, or attach to a session from a hook.
// The normal connect path must still verify the active input before and after
// claiming the decision. Keep at most one outstanding decision per session.
func (h *Hub) prepare(r Request) *Result {
	if r.Early == nil || !r.Early.valid(r.Agent) || !SessionName.MatchString(r.Session) || r.Session == "default" {
		return Error("INVALID_ARGUMENT")
	}
	if _, ok := h.channel.(Subscriber); !ok || h.demo || h.approve == nil || h.Agents[r.Agent] == nil {
		return Error("CONNECT_UNAVAILABLE")
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prune(time.Now())
	key := r.scope()
	if h.closed || h.prompting[key] != nil {
		return Error("ALREADY_CONNECTED")
	}
	if g, ok := h.grants[key]; ok && g.project == r.Early.Project && g.instance == r.Early.Instance && g.Channel == h.channel.Name() {
		return &Result{Status: "authorized"}
	}
	if prev := h.early[key]; prev != nil {
		if prev.prompt == *r.Early {
			return &Result{Status: "pending"}
		}
		h.dropEarly(key)
	}
	ctx, cancel := context.WithCancel(context.Background())
	e := &earlyApproval{prompt: *r.Early, cancel: cancel, done: make(chan struct{})}
	h.early[key] = e
	h.workers.Add(1)
	go func() {
		defer h.workers.Done()
		e.problem = h.approve(ctx, key, e.prompt.Project)
		e.answered = time.Now()
		close(e.done)
		// A slow model must not require a second click. An unclaimed
		// decision expires on the same clock as a normal authorization.
		timer := time.NewTimer(h.AuthorizationTTL)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		h.mu.Lock()
		if h.early[key] == e {
			h.dropEarly(key)
		}
		h.mu.Unlock()
	}()
	return &Result{Status: "pending"}
}

// Called with h.mu held. Once claimed, the connect request owns cancellation.
func (h *Hub) dropEarly(key string) {
	if e := h.early[key]; e != nil {
		delete(h.early, key)
		e.cancel()
	}
}

func (e *earlyApproval) wait(ctx context.Context) (time.Time, *Result) {
	select {
	case <-ctx.Done():
		return time.Time{}, Error("INTERRUPTED")
	case <-e.done:
		return e.answered, e.problem
	}
}
