package feishu

import (
	"context"
	"regexp"
	"strings"

	"mazai/internal/bridge"
)

// lark-cli also interprets inline <at> tags inside text and md elements.
// Do not let the body add recipients alongside explicitly selected members.
var inlineMention = regexp.MustCompile(`(?i)<at(?:[[:space:]]|/?>)`)

type groupMember struct {
	ID   string `json:"member_id"`
	Type string `json:"member_id_type"`
	Name string
}

type memberList struct {
	Chat        string `json:"chat_id"`
	Users       []groupMember
	Total       *int   `json:"user_total"`
	More        bool   `json:"has_more"`
	Token       string `json:"page_token"`
	Truncations []struct{}
}

func (c *Client) mentions(ctx context.Context, chat string, names []string) ([]string, *bridge.Result) {
	var members memberList
	d := c.run(ctx, "group_members", &members, nil, "im", "+chat-members-list", "--as", "user",
		"--chat-id", chat, "--member-types", "user", "--member-id-type", "open_id",
		"--page-all", "--page-limit", "0", "--format", "json")
	if d.Reason != "" {
		return nil, failure("MEMBER_LOOKUP_FAILED", d)
	}
	return members.resolve(chat, names)
}

func (m memberList) resolve(chat string, names []string) ([]string, *bridge.Result) {
	// Uniqueness cannot be established from a partial group roster.
	if m.Chat != chat || m.Users == nil || m.More || m.Token != "" || len(m.Truncations) != 0 {
		return nil, bridge.Error("MEMBER_LOOKUP_FAILED")
	}
	ids := make(map[string]bool, len(m.Users))
	byName := make(map[string]string, len(m.Users))
	missingName := false
	for _, u := range m.Users {
		if !openID.MatchString(u.ID) || u.Type != "" && u.Type != "open_id" {
			return nil, bridge.Error("MEMBER_LOOKUP_FAILED")
		}
		ids[u.ID] = true
		if strings.TrimSpace(u.Name) == "" {
			missingName = true
			continue
		}
		if prev, found := byName[u.Name]; found && prev != u.ID {
			byName[u.Name] = "" // Ambiguous, even if another page repeats the first entry.
		} else {
			byName[u.Name] = u.ID
		}
	}
	if m.Total != nil && *m.Total != len(ids) {
		return nil, bridge.Error("MEMBER_LOOKUP_FAILED")
	}
	var result []string
	seen := make(map[string]bool)
	for _, name := range names {
		id := name
		if !strings.HasPrefix(name, "ou_") {
			if missingName {
				return nil, bridge.Error("MEMBER_LOOKUP_FAILED")
			}
			var found bool
			id, found = byName[name]
			if found && id == "" {
				return nil, bridge.Error("AMBIGUOUS_MEMBER")
			}
		}
		if !ids[id] {
			return nil, bridge.Error("MEMBER_NOT_FOUND")
		}
		if !seen[id] {
			result = append(result, id)
			seen[id] = true
		}
	}
	return result, nil
}
