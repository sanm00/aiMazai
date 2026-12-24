package bridge

import (
	"context"
	"sort"
	"strings"
	"time"
)

const DefaultAuthorizationTTL = 24 * time.Hour

type Lifetime struct {
	AuthorizedAt     time.Time `json:"authorized_at"`
	ExpiresAt        time.Time `json:"expires_at"`
	RemainingSeconds int64     `json:"remaining_seconds"`
}

type SessionInfo struct {
	Waiting int    `json:"waiting"`
	Agent   string `json:"agent"`
	Ref     string `json:"ref"`
	Channel string `json:"channel"`
	Kind    string `json:"kind"`
	Lifetime
}

// Each hub belongs to one channel and bound owner. Keys are either agent/session
// or agent-scoped conversation grants. The public ref is unrelated to either key.
type authorization struct {
	agent, ref, kind string
	start, end       time.Time
}

func (a authorization) lifetime(now time.Time) Lifetime {
	return Lifetime{a.start, a.end, max(0, int64(a.end.Sub(now)/time.Second))}
}

func (h *Hub) removeGrant(key, state string) {
	if g, ok := h.grants[key]; ok {
		delete(h.grants, key)
		if h.Log != nil {
			h.Log("authorization", state, g.ref, g.agent, nil)
		}
	}
}

func (h *Hub) expireGrants(now time.Time) {
	for key, g := range h.grants {
		if !now.Before(g.end) {
			h.removeGrant(key, "expired")
		}
	}
}

func (h *Hub) waiting(now time.Time) map[string]int {
	counts := make(map[string]int)
	for _, p := range h.requests {
		p.expire(now)
		if p.active() {
			counts[p.session]++
		}
	}
	return counts
}

func (h *Hub) sessions(now time.Time) []SessionInfo {
	counts := h.waiting(now)
	out := make([]SessionInfo, 0, len(h.grants))
	for key, g := range h.grants {
		out = append(out, SessionInfo{Waiting: counts[key], Agent: g.agent, Ref: g.ref, Channel: h.channel.Name(), Kind: g.kind, Lifetime: g.lifetime(now)})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Agent == out[j].Agent {
			return out[i].Ref < out[j].Ref
		}
		return out[i].Agent < out[j].Agent
	})
	return out
}

// A display reference can only narrow a revocation. Never accept a grant
// secret or a session ID as a display reference.
func (h *Hub) revokeRef(ref string) *Result {
	if len(ref) < 6 {
		return Error("INVALID_REF")
	}
	var match string
	for key, g := range h.grants {
		if strings.HasPrefix(g.ref, ref) {
			if match != "" {
				return Error("AMBIGUOUS_REF")
			}
			match = key
		}
	}
	if match == "" {
		return Error("UNKNOWN_REF")
	}
	h.revoke(match)
	return &Result{Status: "revoked"}
}

func (h *Hub) revoke(scope string) {
	for key := range h.grants {
		if scope == "" || key == scope {
			h.removeGrant(key, "revoked")
		}
	}
	for key, cancel := range h.prompting {
		if scope == "" || key == scope {
			cancel()
		}
	}
	for _, p := range h.requests {
		if scope == "" || p.session == scope {
			p.cancel()
		}
	}
}

// Called with mu held. Never block cancellation or other sessions on the GUI.
func (h *Hub) authorize(ctx context.Context, r Request) *Result {
	if r.To != "" || r.Department != "" || r.Text != "" || r.Grant != "" {
		return Error("INVALID_AUTHORIZATION")
	}
	if _, ok := h.channel.(Subscriber); !ok {
		return Error("ASK_UNSUPPORTED")
	}
	anonymous := r.Session == "default"
	if anonymous && r.Renew {
		return Error("SESSION_REQUIRED")
	}
	if h.demo && !anonymous {
		return &Result{Status: "authorized"}
	}
	key := r.scope()
	if g, ok := h.grants[key]; ok && !r.Renew {
		life := g.lifetime(time.Now())
		return &Result{Status: "authorized", Ref: g.ref, Lifetime: &life}
	}
	if !h.demo && h.approve == nil {
		return Error("ASK_PROMPT_UNAVAILABLE")
	}
	label := r.Agent + " / " + r.Session
	kind := "session"
	ref := randomID()[:12]
	if anonymous {
		r.Grant = "grant_" + randomID()
		key = r.scope()
		label = "临时对话 " + r.Agent + " / " + ref
		kind = "conversation"
	}
	if h.prompting[key] != nil {
		return Error("ASK_IN_PROGRESS")
	}
	promptCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	h.prompting[key] = cancel
	if h.Log != nil {
		h.Log("authorization", "requested", ref, r.Agent, nil)
	}
	var problem *Result
	if !h.demo {
		h.mu.Unlock()
		problem = h.approve(promptCtx, label, r.Project)
		h.mu.Lock()
	}
	delete(h.prompting, key)
	if promptCtx.Err() != nil {
		return &Result{Status: "cancelled"}
	}
	if problem != nil {
		return problem
	}

	// Use a wall-clock expiry so sleeping the Mac does not extend a grant.
	now := time.Now().Round(0)
	g := authorization{agent: r.Agent, ref: ref, kind: kind, start: now, end: now.Add(h.AuthorizationTTL)}
	h.grants[key] = g
	life := g.lifetime(now)
	res := &Result{Status: "authorized", Ref: g.ref, Lifetime: &life}
	res.Grant = r.Grant
	if h.Log != nil {
		state := "granted"
		if r.Renew {
			state = "renewed"
		}
		h.Log("authorization", state, ref, r.Agent, nil)
	}
	return res
}

// Reserve at most one question at a time for each temporary conversation.
// A named session can still have several independent requests.
func (h *Hub) approval(r Request) (time.Time, bool, *Result) {
	scope := r.scope()
	if r.Grant == "" {
		if h.demo {
			return time.Time{}, true, nil
		}
		g, ok := h.grants[scope]
		return g.end, ok && time.Now().Before(g.end), nil
	}

	// Check the previous round before reading the grant. Expiry can
	// remove it even if the timer has not run since the Mac woke up.
	for _, p := range h.requests {
		if p.session != scope || !p.active() {
			continue
		}
		p.expire(time.Now())
		if p.active() {
			return time.Time{}, false, Error("ASK_IN_PROGRESS")
		}
		break
	}
	g, ok := h.grants[scope]
	if !ok || !time.Now().Before(g.end) {
		return time.Time{}, false, Error("UNKNOWN_GRANT")
	}
	return g.end, true, nil
}
