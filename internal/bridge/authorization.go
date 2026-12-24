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
// or an opaque single-use grant. The public ref is unrelated to either key.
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
	for key := range h.grants {
		if scope == "" || key == scope {
			h.removeGrant(key, "revoked")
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
	if h.demo {
		return &Result{Status: "authorized"}
	}
	key := r.scope()
	if g, ok := h.grants[key]; ok && !r.Renew {
		life := g.lifetime(time.Now())
		return &Result{Status: "authorized", Ref: g.ref, Lifetime: &life}
	}
	if h.approve == nil {
		return Error("ASK_PROMPT_UNAVAILABLE")
	}
	label := r.Agent + " / " + r.Session
	kind := "session"
	ref := randomID()[:12]
	if anonymous {
		key = "grant_" + randomID()
		label = "一次性请求 " + r.Agent + " / " + ref
		kind = "once"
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
	h.mu.Unlock()
	problem := h.approve(promptCtx, label, r.Project)
	h.mu.Lock()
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
	if anonymous {
		res.Grant = key
	}
	if h.Log != nil {
		state := "granted"
		if r.Renew {
			state = "renewed"
		}
		h.Log("authorization", state, ref, r.Agent, nil)
	}
	return res
}

// Called under the same lock as request creation. A renewal cannot extend the
// deadline already captured by an in-flight request.
func (h *Hub) takeApproval(r Request) (time.Time, bool) {
	if h.demo {
		return time.Time{}, true
	}
	if r.Session != "default" {
		g, ok := h.grants[r.scope()]
		return g.end, ok && r.Grant == "" && time.Now().Before(g.end)
	}
	g, ok := h.grants[r.Grant]
	if !ok || g.kind != "once" || g.agent != r.Agent {
		return time.Time{}, false
	}
	h.removeGrant(r.Grant, "used")
	return g.end, time.Now().Before(g.end)
}
