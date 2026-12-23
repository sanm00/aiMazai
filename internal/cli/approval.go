package cli

import (
	"context"
	_ "embed"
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
func confirmAsk(ctx context.Context, session, project string) *bridge.Result {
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
	out, err := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", dialog, "--", session, project).Output()
	if ctx.Err() == context.DeadlineExceeded {
		return bridge.Error("ASK_TIMEOUT")
	}
	if err != nil {
		return bridge.Error("ASK_PROMPT_UNAVAILABLE")
	}
	switch strings.TrimSpace(string(out)) {
	case "approved":
		return nil
	case "expired":
		return bridge.Error("ASK_TIMEOUT")
	case "denied":
		return bridge.Error("ASK_DENIED")
	default:
		return bridge.Error("ASK_PROMPT_UNAVAILABLE")
	}
}
