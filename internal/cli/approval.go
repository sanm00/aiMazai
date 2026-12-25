package cli

import (
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"

	"mazai/internal/bridge"
)

//go:embed dialog.applescript
var dialog string

// Everything after the script is data, never AppleScript source. No message
// contents, model output or credentials are passed to the dialog.
func confirmConnect(ctx context.Context, session, project, channel string, ttl time.Duration) *bridge.Result {
	ctx, cancel := context.WithTimeout(ctx, 65*time.Second)
	defer cancel()
	project = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, project)
	if project == "" || len(project) > 255 {
		project = "未知"
	}
	duration := ttl.String()
	if ttl%time.Hour == 0 {
		duration = fmt.Sprintf("%d 小时", ttl/time.Hour)
	} else if ttl%time.Minute == 0 {
		duration = fmt.Sprintf("%d 分钟", ttl/time.Minute)
	}
	expires := time.Now().Add(ttl).Format("2006-01-02 15:04:05 -07:00")
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", dialog, "--", session, project, channel, duration, expires).Output()
	if ctx.Err() == context.DeadlineExceeded {
		return bridge.Error("CONNECT_TIMEOUT")
	}
	if err != nil {
		return bridge.Error("CONNECT_PROMPT_UNAVAILABLE")
	}
	switch strings.TrimSpace(string(out)) {
	case "approved":
		return nil
	case "expired":
		return bridge.Error("CONNECT_TIMEOUT")
	case "denied":
		return bridge.Error("CONNECT_DENIED")
	default:
		return bridge.Error("CONNECT_PROMPT_UNAVAILABLE")
	}
}
