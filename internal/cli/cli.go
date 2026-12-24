// Package cli implements the local client, service and account setup.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"mazai/internal/bridge"
)

const usage = `AI 马仔 · mazai
  mazai --version                            查看构建版本
  mazai init                                 本机确认或重新绑定当前身份
  mazai doctor                               检查登录及渠道预检，不投递消息
  mazai serve [--live] [--config FILE]       前台模式，默认离线演示
  mazai logs [-n 50] [-f]                    查看服务日志，-f 持续跟踪
  mazai status                               查看服务与当前会话授权
  mazai authorize                            任务开始时在本机授权，不发消息
  mazai revoke [--grant 编号]                 撤销会话授权或未使用的一次性授权
  mazai stop                                 停止服务并清空所有会话授权
  mazai send --to 姓名 [--department 部门] "正文"
  mazai ask [--grant 编号] [--timeout 24h] [--wait 时长] "结果"  只发给本人
  mazai wait [--wait 时长] req_...
  mazai cancel [req_...]                     无稳定会话或有多个等待时必须指定 ID
  mazai cancel --hook                        可选的 Codex 本地接管增强
  mazai session                              查看当前会话名

初始化后 authorize、send、ask 按需启动服务。仅 authorize 弹窗，稳定会话可复用授权。
若 authorize 返回 grant_id，完成时用 ask --grant 编号。缺少有效授权时 ask 只通知，不等回复。
默认持续等待到回复、取消或请求过期。分段等待结束或意外断线后，请在 30 秒内用 wait 接续。
客户端支持 --agent 名称、--session 会话名、--via 渠道。正文可用 --stdin 传入。
无需设置环境变量。自动识别 CODEX_THREAD_ID，无稳定标识时按请求隔离。
`

func agentName() string {
	if session() != "default" {
		return "codex"
	}
	return "unknown"
}

func session() string {
	if id := os.Getenv("CODEX_THREAD_ID"); bridge.SessionName.MatchString(id) {
		return id
	}
	return "default"
}

func parse(args []string, input io.Reader) (bridge.Request, error) {
	r := bridge.Request{Op: args[0]}
	f := flag.NewFlagSet(r.Op, flag.ContinueOnError)
	f.StringVar(&r.Agent, "agent", agentName(), "Agent 名称，例如 codex、claude-code 或 cursor")
	f.StringVar(&r.Session, "session", "", "本地会话名")
	f.StringVar(&r.Via, "via", "", "渠道名称")
	stdin := false
	if r.Op == "ask" || r.Op == "send" {
		f.BoolVar(&stdin, "stdin", false, "从标准输入读取正文")
		f.StringVar(&r.To, "to", "", "仅 send 支持，接收人姓名、企业邮箱或 me")
		f.StringVar(&r.Department, "department", "", "仅 send 支持，部门关键词")
	}
	if r.Op == "ask" || r.Op == "revoke" {
		f.Func("grant", "authorize 返回的一次性授权编号", func(value string) error {
			if strings.TrimSpace(value) == "" {
				return errors.New("一次性授权编号不能为空")
			}
			r.Grant = value
			return nil
		})
	}
	if r.Op == "ask" {
		f.DurationVar(&r.Timeout, "timeout", 0, "覆盖服务端有效期，最长 24h")
	}
	if r.Op == "ask" || r.Op == "wait" {
		f.DurationVar(&r.Wait, "wait", 24*time.Hour, "默认等到请求结束。0 立即返回，须在 30 秒内用 wait 接续")
	}
	if err := f.Parse(args[1:]); err != nil {
		return r, err
	}
	bad := errors.New("命令参数错误，详见 mazai --help")
	r.Agent = strings.ToLower(r.Agent)
	if !bridge.AgentName.MatchString(r.Agent) {
		return r, errors.New("Agent 名称必须以英文字母开头，仅支持字母、数字、短横线和下划线，最长 32 字符")
	}
	if r.Session == "" {
		r.Session = "default"
		if r.Agent == "codex" {
			r.Session = session()
		}
	}
	if r.Op == "send" {
		r.Session = "default"
	}
	if !bridge.SessionName.MatchString(r.Session) || r.Wait < 0 || r.Wait > 24*time.Hour {
		return r, bad
	}
	if r.Op == "ask" {
		var timeoutSet, recipientSet bool
		f.Visit(func(fl *flag.Flag) {
			switch fl.Name {
			case "timeout":
				timeoutSet = true
			case "to", "department":
				recipientSet = true
			}
		})
		if recipientSet {
			return r, errors.New(bridge.AskSelfOnly + "：ask 只能发给绑定的本人，请省略 --to 和 --department。给他人发消息请使用 send。")
		}
		if timeoutSet && (r.Timeout <= 0 || r.Timeout > 24*time.Hour) {
			return r, bad
		}
	}
	switch r.Op {
	case "ask", "send":
		if stdin {
			if f.NArg() != 0 {
				return r, bad
			}
			data, err := io.ReadAll(io.LimitReader(input, 16385))
			if err != nil {
				return r, err
			}
			r.Text = string(data)
		} else if f.NArg() == 1 {
			r.Text = f.Arg(0)
		} else {
			return r, bad
		}
		if len(r.Text) > 16384 || strings.TrimSpace(r.Text) == "" {
			return r, errors.New("正文不能为空或超过 16384 字节")
		}
		if r.Op == "send" && r.To == "" {
			return r, bad
		}
	case "wait", "cancel":
		if f.NArg() > 1 || (f.NArg() == 0 && r.Op != "cancel") {
			return r, bad
		}
		r.ID = f.Arg(0)
		if f.NArg() == 1 && r.ID == "" {
			return r, bad
		}
	case "session", "status", "authorize", "revoke", "stop":
		if f.NArg() != 0 {
			return r, bad
		}
	default:
		return r, bad
	}
	return r, nil
}

// Only inspect the hook type and session. Never forward the local prompt.
func hookSession(in io.Reader) string {
	var event struct {
		Kind    string `json:"hook_event_name"`
		Session string `json:"session_id"`
	}
	if json.NewDecoder(io.LimitReader(in, 4<<20)).Decode(&event) != nil || (event.Kind != "UserPromptSubmit" && event.Kind != "Interrupt") || !bridge.SessionName.MatchString(event.Session) {
		return ""
	}
	return event.Session
}

// Run returns a process exit code and an optional diagnostic for stderr.
func Run(ctx context.Context, args []string, version string) (int, error) {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		fmt.Print(usage)
		return 0, nil
	}
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Println("mazai", version)
		return 0, nil
	}
	dir, err := homeDir()
	if err != nil {
		return 1, err
	}
	if args[0] == "logs" {
		return 0, showLogs(ctx, dir, args[1:])
	}
	if args[0] == "init" || args[0] == "doctor" {
		if len(args) != 1 {
			return 2, errors.New("init 和 doctor 无需参数")
		}
		return 0, setup(ctx, dir, args[0])
	}
	if args[0] == "serve" {
		return 0, serve(ctx, dir, args[1:], false)
	}
	if args[0] == "_service" {
		err := serve(ctx, dir, []string{"--live"}, true)
		if err != nil {
			fmt.Println(err)
		}
		return 0, err
	}
	if len(args) == 2 && args[0] == "cancel" && args[1] == "--hook" {
		id := hookSession(os.Stdin)
		if id == "" {
			return 0, nil
		}
		if id == "default" {
			return 0, nil
		}
		hookCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		_, _ = call(hookCtx, filepath.Join(dir, "bridge.sock"), bridge.Request{Op: "cancel", Session: id, Agent: "codex"})
		return 0, nil
	}
	r, err := parse(args, os.Stdin)
	if err != nil {
		return 2, err
	}
	if r.Op == "session" {
		fmt.Println(r.Session)
		return 0, nil
	}
	path := filepath.Join(dir, "bridge.sock")
	if r.Op == "send" || r.Op == "ask" || r.Op == "authorize" {
		if err := ensureService(ctx, dir, r); err != nil {
			return 1, err
		}
		if cwd, err := os.Getwd(); err == nil {
			r.Project = filepath.Base(cwd)
		}
	}
	res, err := call(ctx, path, r)
	if errors.Is(err, errOffline) && (r.Op == "status" || r.Op == "stop") {
		res.Status = "stopped"
		err = nil
	}
	if (r.Op == "status" && res.Code == "SESSION_NOT_ALLOWED") || res.Code == "UNKNOWN_COMMAND" {
		return 1, errLegacy
	}
	if err == nil && r.Op == "ask" && res.Status == "waiting" && r.Wait > 0 {
		// Keep stdout machine-readable and publish the recovery ID immediately.
		json.NewEncoder(os.Stderr).Encode(res)
		r.Op, r.ID, r.Text, r.Grant = "wait", res.ID, "", ""
		res, err = call(ctx, path, r)
	}
	// Never turn a signal before the ask receipt into a session-wide
	// cancellation. The server observes a disconnected ask via its context.
	if ctx.Err() != nil && r.Op == "ask" && res.ID != "" {
		r.ID = res.ID
	}
	if ctx.Err() != nil && (r.Op == "ask" || r.Op == "wait") && r.ID != "" {
		cleanup, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		r.Op, r.Text, r.Wait = "cancel", "", 0
		res, err = call(cleanup, path, r)
	}
	if err != nil {
		return 1, err
	}
	if err = json.NewEncoder(os.Stdout).Encode(res); err != nil {
		return 1, err
	}
	if res.Status == "error" {
		return 1, nil
	}
	return 0, nil
}
