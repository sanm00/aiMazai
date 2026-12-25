package feishu

import (
	"context"
	"regexp"
	"strings"
	"unicode/utf8"

	"mazai/internal/bridge"
)

var chatID = regexp.MustCompile(`^oc_[a-zA-Z0-9_-]{1,120}$`)

func (*Client) SupportsGroups() bool { return true }

type chat struct {
	ID       string `json:"chat_id"`
	Name     string
	Mode     string `json:"chat_mode"`
	Status   string `json:"chat_status"`
	External *bool
}

type chatSearch struct {
	Chats  []chat
	More   bool   `json:"has_more"`
	Token  string `json:"page_token"`
	Notice string
}

func (s chatSearch) resolve(name string) (string, *bridge.Result) {
	if s.More || s.Token != "" || s.Notice != "" || len(s.Chats) >= 100 {
		return "", bridge.Error("GROUP_ID_REQUIRED")
	}
	var id string
	for _, g := range s.Chats {
		if g.Name != name {
			continue
		}
		if id != "" || !chatID.MatchString(g.ID) {
			return "", bridge.Error("GROUP_ID_REQUIRED")
		}
		id = g.ID
	}
	if id == "" {
		return "", bridge.Error("GROUP_NOT_FOUND")
	}
	return id, nil
}

// Verify even explicit IDs, so a private chat or external group cannot be
// selected through --group. Do this before uploading any file.
func (c *Client) group(ctx context.Context, target string) (string, *bridge.Result) {
	id := target
	byID := strings.HasPrefix(target, "oc_")
	if !byID {
		if utf8.RuneCountInString(target) > 64 {
			return "", bridge.Error("GROUP_ID_REQUIRED")
		}
		var s chatSearch
		d := c.run(ctx, "group_search", &s, nil, "im", "+chat-search", "--as", "user", "--query", target, "--disable-search-by-user", "--search-types", "private,public_joined", "--page-size", "100", "--format", "json")
		if d.Reason != "" {
			return "", failure("GROUP_LOOKUP_FAILED", d)
		}
		var problem *bridge.Result
		id, problem = s.resolve(target)
		if problem != nil {
			return "", problem
		}
	}
	if !chatID.MatchString(id) {
		return "", bridge.Error("GROUP_UNAVAILABLE")
	}
	var g chat
	d := c.run(ctx, "group_get", &g, nil, "im", "chats", "get", "--as", "user", "--chat-id", id, "--format", "json")
	if d.Reason != "" {
		return "", failure("GROUP_LOOKUP_FAILED", d)
	}
	if (g.ID != "" && g.ID != id) || (!byID && g.Name != target) ||
		(g.Mode != "group" && g.Mode != "topic") || g.Status != "normal" || g.External == nil || *g.External {
		return "", bridge.Error("GROUP_UNAVAILABLE")
	}
	return id, nil
}
