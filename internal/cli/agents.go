package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"text/tabwriter"

	"mazai/internal/agent"
	"mazai/internal/agent/codex"
	"mazai/internal/agent/dsh"
)

var deepseek = &dsh.Adapter{}

var agentAdapters = map[string]agent.Adapter{"codex": codex.Adapter{}, "deepseek": deepseek}

func (c command) showAgents(ctx context.Context, home string) error {
	type info struct {
		Name      string `json:"agent"`
		Status    string `json:"status"`
		Installed bool   `json:"cli_found"`
		Bridge    *bool  `json:"bridge_ready,omitempty"`
	}
	skill := true
	for _, file := range skillFiles {
		st, err := os.Stat(filepath.Join(home, ".agents", "skills", "mazai", file))
		if err != nil || !st.Mode().IsRegular() {
			skill = false
			break
		}
	}
	root := filepath.Join(home, ".mazai", "plugins")
	exe, err := os.Stat(filepath.Join(root, "mazai"))
	linked := err == nil && exe.Mode().IsRegular() && exe.Mode().Perm()&0111 != 0
	rows := make([]info, 0, len(agentAdapters))
	for name := range agentAdapters {
		row := info{Name: name, Status: "uninitialized"}
		if name == "deepseek" {
			ready := dsh.Probe()
			row.Bridge = &ready
			_, e := exec.LookPath("dsh")
			row.Installed = e == nil || desktopInstalled()
			profile := desktopProfile(home)
			if skill && linked && pluginIntact(c.assets, profile, filepath.Join(root, "dsh")) {
				row.Status = "offline"
				if ready {
					row.Status = "ready"
				}
			}
		} else if name == "codex" {
			row.Installed = codex.BinDir() != ""
			if skill && linked && row.Installed && codexSource(c.assets, filepath.Join(root, "codex"), false) == nil {
				row.Status = codex.HookStatus(ctx)
			}
		}
		rows = append(rows, row)
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	if c.machine {
		return writeJSON(rows)
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "AGENT\tINSTALLED\tSTATUS")
	for _, r := range rows {
		name, installed := r.Name, "no"
		if name == "deepseek" {
			name = "dsh"
		}
		if r.Installed {
			installed = "yes"
		}
		fmt.Fprintf(w, "%s\t%s\t%s\n", name, installed, r.Status)
	}
	return w.Flush()
}
