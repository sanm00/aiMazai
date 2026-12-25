package cli

import (
	"fmt"
	"os/exec"
	"sort"

	"mazai/internal/agent"
	"mazai/internal/agent/codex"
)

var agentAdapters = map[string]agent.Adapter{"codex": codex.Adapter{}}

func showAgents(machine bool) error {
	type info struct {
		Name      string `json:"agent"`
		Installed bool   `json:"cli_found"`
	}
	rows := make([]info, 0, len(agentAdapters))
	for name := range agentAdapters {
		_, err := exec.LookPath(name)
		rows = append(rows, info{name, err == nil})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Name < rows[j].Name })
	if machine {
		return writeJSON(rows)
	}
	for _, r := range rows {
		state := "未找到 CLI"
		if r.Installed {
			state = "已找到 CLI，连接时验证会话"
		}
		fmt.Println(r.Name, state)
	}
	return nil
}
