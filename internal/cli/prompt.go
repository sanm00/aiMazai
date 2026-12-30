package cli

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"mazai/internal/bridge"
)

// Only accelerate explicit requests. A question, a quoted example or an
// ambiguous instruction is still handled by the Skill in the usual way.
var takeover = regexp.MustCompile(`(?i)^(?:请|麻烦)?(?:由|让|用|使用|交给)?(?:马仔|mazai)(?:请)?接管(?:一下)?(?:当前|这个|本)?(?:任务|会话)?(?:吧|了)?$`)
var completion = regexp.MustCompile(`(?i)^(?:任务)?(?:完成|做完|结束|处理完|执行完)(?:之后|后)?(?:请|麻烦)?(?:用|使用|通过|让|由)?(?:马仔|mazai)(?:通知我|告诉我|提醒我|(?:把结果)?发给我)$`)

func wantsPrompt(text string) bool {
	text = strings.TrimSpace(text)
	if !strings.Contains(text, "马仔") && !strings.Contains(strings.ToLower(text), "mazai") {
		return false
	}
	if strings.ContainsAny(text, "`\"“”「」『』<>?？") {
		return false
	}
	if strings.Contains(text, "不要通知") || strings.Contains(text, "不用回复") || strings.Contains(text, "单向") || strings.Contains(text, "无需回复") {
		return false
	}
	text = strings.TrimRight(text, "。.!！")
	text = strings.NewReplacer("马仔，接管", "马仔接管", "马仔,接管", "马仔接管").Replace(text)
	for _, part := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune("，,。！!；;\n", r)
	}) {
		part = strings.Join(strings.Fields(part), "")
		if takeover.MatchString(part) || completion.MatchString(part) {
			return true
		}
	}
	return false
}

func nativeRequest(host string, input io.Reader) (bridge.Request, bool) {
	var e struct {
		Event                                  string `json:"hook_event_name"`
		Session                                string `json:"session_id"`
		Turn                                   string `json:"turn_id"`
		Agent                                  string `json:"agent_id"`
		AgentType                              string `json:"agent_type"`
		Cwd, Prompt, Instance, Message, Digest string
	}
	data, err := io.ReadAll(io.LimitReader(input, 1<<20))
	if err != nil || len(data) >= 1<<20 || json.Unmarshal(data, &e) != nil || e.Agent != "" || e.AgentType != "" ||
		!bridge.SessionName.MatchString(e.Session) || e.Session == "default" || !filepath.IsAbs(e.Cwd) || !wantsPrompt(e.Prompt) {
		return bridge.Request{}, false
	}
	p := &bridge.Prompt{Project: e.Cwd}
	switch host {
	case "codex":
		if e.Event != "UserPromptSubmit" || !bridge.SessionName.MatchString(e.Turn) {
			return bridge.Request{}, false
		}
		p.Turn, p.Digest = e.Turn, bridge.PromptDigest(e.Prompt)
	case "deepseek":
		if e.Event != "agent/inbox/inserted" || e.Instance == "" || e.Message == "" || len(e.Digest) != 64 {
			return bridge.Request{}, false
		}
		p.Instance, p.Message, p.Digest = e.Instance, e.Message, e.Digest
	default:
		return bridge.Request{}, false
	}
	return bridge.Request{Op: "prepare", Agent: host, Session: e.Session, Early: p}, true
}

// Host events are advisory. Don't block input, emit hook output, start an
// unconfigured service, or take over the Skill's responsibility to connect.
func nativePrompt(ctx context.Context, host string, input io.Reader) {
	r, ok := nativeRequest(host, input)
	if !ok {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	if _, err := os.Stat(filepath.Join(home, ".mazai", "config.json")); err != nil {
		return
	}
	dir, err := homeDir()
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	if ensureService(ctx, dir, r) == nil {
		_, _ = call(ctx, filepath.Join(dir, "bridge.sock"), r)
	}
}
