package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"mazai/internal/bridge"
	"mazai/internal/settings"
)

type channelInfo struct {
	Channel      string   `json:"channel"`
	Default      bool     `json:"default"`
	Binding      string   `json:"binding"`
	Status       string   `json:"status"`
	MaxFileBytes int      `json:"max_file_bytes,omitempty"`
	Capabilities []string `json:"capabilities"`
}

func channels(cfg settings.Config, live bridge.Result) []channelInfo {
	rows := make([]channelInfo, 0, len(adapters))
	for _, a := range adapters {
		row := channelInfo{Channel: a.name, Default: cfg.Channel() == a.name, Capabilities: a.capabilities, MaxFileBytes: a.maxFileBytes}
		bound, err := a.bound(cfg)
		switch {
		case err != nil:
			row.Binding, row.Status = "invalid", "error"
		case !bound:
			row.Binding, row.Status = "unbound", "unbound"
		case live.Channel == a.name && live.Listening:
			row.Binding, row.Status = "bound", "listening"
		default:
			row.Binding, row.Status = "bound", "idle"
		}
		rows = append(rows, row)
	}
	return rows
}

func showList(ctx context.Context, dir, op string, asJSON bool) error {
	if op == "channels" {
		op = "status"
	}
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := call(check, filepath.Join(dir, "bridge.sock"), bridge.Request{Op: op})
	if errors.Is(err, errOffline) {
		res = bridge.Result{Status: "stopped"}
	} else if err != nil {
		return err
	}
	if res.Code == "UNKNOWN_COMMAND" || (op == "status" && res.Status == "running" && res.Channel == "") {
		return errLegacy
	}
	if res.Status != "running" && res.Status != "stopped" {
		return errors.New("无法读取服务状态")
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	if op == "sessions" {
		rows := res.Sessions
		if rows == nil {
			rows = []bridge.SessionInfo{}
		}
		if asJSON {
			return writeJSON(rows)
		}
		if len(rows) == 0 {
			fmt.Println("暂无有效授权")
			return nil
		}
		fmt.Fprintln(w, "AGENT\tREF\tCHANNEL\tKIND\tWAITING\tEXPIRES AT\tREMAINING")
		for _, r := range rows {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%d\t%s\t%s\n", r.Agent, r.Ref, r.Channel, r.Kind, r.Waiting, r.ExpiresAt.Format(time.RFC3339), time.Duration(r.RemainingSeconds)*time.Second)
		}
	} else {
		cfg, _, err := settings.Read(dir, "")
		if err != nil {
			return err
		}
		rows := channels(cfg, res)
		if asJSON {
			return writeJSON(rows)
		}
		fmt.Fprintln(w, "CHANNEL\tDEFAULT\tBINDING\tSTATUS\tCAPABILITIES")
		for _, r := range rows {
			mark := ""
			if r.Default {
				mark = "*"
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Channel, mark, r.Binding, r.Status, strings.Join(r.Capabilities, ", "))
		}
	}
	return w.Flush()
}
