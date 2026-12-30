// Command mazai connects a local Agent to a messaging channel.
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"mazai/internal/cli"
)

var version = "v1.3.0"

// Release builds embed the prepacked plugin. A source build embeds its sources.
//
//go:embed skills/mazai/SKILL.md skills/mazai/agents/openai.yaml skills/mazai/assets/icon.svg scripts/install-dsh.sh plugins all:plugins/codex
var assets embed.FS

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := cli.Run(ctx, os.Args[1:], version, assets)
	cancel()
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if code == 0 {
			code = 1
		}
	}
	os.Exit(code)
}
