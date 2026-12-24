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

const usage = `AI 马仔 · Mazai
用法  mazai <命令> [选项]

快速开始
  init [--via 渠道]            初始化配置，在本机确认身份
  status [请求编号]            查看服务和会话，或只读查看一次提问
  config                     查看脱敏配置
  doctor [--via 渠道]          预检环境和账号，不发送消息

消息交互
  send --to 收件人 "正文"      给同事用本人身份，给自己用机器人身份
  send --to 收件人 --file 路径  常见图片直接展示，其他文件作为附件
  ask "正文"                  仅向本人提问一轮，多轮交互复用授权
  cancel [请求编号]            取消等待，或用 --grant 结束临时对话

渠道管理
  channels                   查看绑定与监听状态
  channels add 渠道           接入或重新绑定
  channels remove 渠道        移除本地绑定
  channels set-default 渠道   设置默认渠道

会话管理
  sessions                   查看有效授权、到期时间和等待数
  auth [--renew]             在任务开始时申请或续期授权
  revoke [--ref 短编号|--all]  撤销当前、指定或全部授权

服务管理
  logs [-n 50] [-f]          查看服务日志，可用 --agent 过滤
  stop                       停止整个服务，清空授权与等待

高级命令
  wait 请求编号               接续已有等待
  serve --live               前台运行真实服务
  demo                       本机离线演示

选项  --via 单次指定渠道    --json 结构化输出    --version 版本    --help 帮助
操作示例及参数见 mazai <命令> --help。所有选项放在正文或编号前。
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

type command struct {
	bridge.Request
	machine bool
	action  string
	lines   int
	follow  bool
}

func (c *command) parse(args []string, input io.Reader) error {
	c.Op = args[0]
	args = args[1:]
	if c.Op == "auth" {
		c.Op = "authorize"
	}
	if c.Op == "channels" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		c.action, args = args[0], args[1:]
		if len(args) == 2 && args[1] == "--json" {
			args = []string{"--json", args[0]}
		}
	}
	f := flag.NewFlagSet(c.Op, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.BoolVar(&c.machine, "json", c.machine, "结构化输出")
	switch c.Op {
	case "init", "doctor", "config", "channels", "sessions", "stop":
	case "logs":
		f.IntVar(&c.lines, "n", 50, "最近多少行，0 到 10000")
		f.BoolVar(&c.follow, "f", false, "持续查看新日志")
		f.BoolVar(&c.follow, "follow", false, "持续查看新日志")
		f.StringVar(&c.Agent, "agent", "", "只看指定 Agent 的日志")
	case "authorize", "revoke", "send", "ask", "wait", "cancel", "session", "status":
		f.StringVar(&c.Agent, "agent", agentName(), "调用方名称，例如 codex、deepseek")
		if c.Op != "send" {
			f.StringVar(&c.Session, "session", "", "已有会话 ID，Codex 自动识别")
		}
	default:
		return errors.New("未知命令，详见 mazai --help")
	}
	switch c.Op {
	case "init", "doctor", "send", "ask", "authorize", "revoke", "wait", "cancel", "status":
		f.StringVar(&c.Via, "via", "", "指定 IM 渠道")
	}
	var stdin bool
	var file string
	if c.Op == "send" || c.Op == "ask" {
		f.BoolVar(&stdin, "stdin", false, "从标准输入读取正文，超过 16 KiB 自动转 Markdown 文件")
		f.StringVar(&file, "file", "", "本地图片或文件，不能同时传正文或 --stdin")
	}
	if c.Op == "send" {
		f.StringVar(&c.To, "to", "", "收件人姓名、企业邮箱或 me")
		f.StringVar(&c.Department, "department", "", "部门关键词，仅用于同事消歧")
	}
	switch c.Op {
	case "ask", "wait", "cancel", "status", "revoke":
		f.StringVar(&c.Grant, "grant", "", "无稳定会话时，沿用本次 auth 返回的临时对话编号")
	}
	if c.Op == "authorize" {
		f.BoolVar(&c.Renew, "renew", false, "本机确认稳定会话续期")
	}
	if c.Op == "revoke" {
		f.BoolVar(&c.All, "all", false, "撤销全部授权并取消所有等待")
		f.StringVar(&c.Ref, "ref", "", "sessions 中的短编号")
	}
	if c.Op == "ask" {
		f.DurationVar(&c.Timeout, "timeout", 0, "总有效期，最长 24h")
	}
	if c.Op == "ask" || c.Op == "wait" {
		f.DurationVar(&c.Wait, "wait", 24*time.Hour, "本次阻塞时间，分段结束后 30 秒内接续")
	}
	f.Usage = func() {}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Println("用法  mazai " + examples[c.Op])
			f.SetOutput(os.Stdout)
			f.PrintDefaults()
			return err
		}
		if c.Op == "ask" && (strings.HasSuffix(err.Error(), ": -to") || strings.HasSuffix(err.Error(), ": -department")) {
			return errors.New(bridge.AskSelfOnly + "：ask 只发给本人，指定收件人请用 send")
		}
		return err
	}
	bad := errors.New("用法  mazai " + examples[c.Op])
	seen := map[string]bool{}
	f.Visit(func(v *flag.Flag) { seen[v.Name] = true })
	if seen["grant"] && strings.TrimSpace(c.Grant) == "" ||
		seen["ref"] && c.Ref == "" || seen["via"] && c.Via == "" || seen["session"] && c.Session == "" {
		return bad
	}
	if c.All || c.Ref != "" {
		if seen["session"] || seen["agent"] || seen["grant"] || seen["via"] || c.All && c.Ref != "" {
			return bad
		}
		c.Session = "default"
	}
	if f.Lookup("agent") != nil && c.Op != "logs" {
		c.Agent = strings.ToLower(c.Agent)
		if !bridge.AgentName.MatchString(c.Agent) {
			return errors.New("Agent 名称必须以英文字母开头，最长 32 字符")
		}
		if c.Session == "" {
			c.Session = "default"
			if c.Agent == "codex" && c.Op != "send" {
				c.Session = session()
			}
		}
		if !bridge.SessionName.MatchString(c.Session) || (c.Grant != "" && c.Session != "default") {
			return bad
		}
	}
	if c.Wait < 0 || c.Wait > 24*time.Hour || seen["timeout"] && (c.Timeout <= 0 || c.Timeout > 24*time.Hour) {
		return bad
	}
	switch c.Op {
	case "logs":
		c.Agent = strings.ToLower(c.Agent)
		if c.lines < 0 || c.lines > 10000 || f.NArg() != 0 || seen["agent"] && !bridge.AgentName.MatchString(c.Agent) {
			return bad
		}
	case "channels":
		if c.action == "" && f.NArg() == 0 {
			return nil
		}
		if (c.action != "add" && c.action != "remove" && c.action != "set-default") || f.NArg() != 1 || f.Arg(0) == "" {
			return bad
		}
		c.Via = f.Arg(0)
	case "ask", "send":
		if c.Op == "send" && (strings.TrimSpace(c.To) == "" || c.Department != "" && c.To == "me") {
			return bad
		}
		if seen["file"] {
			if file == "" || seen["stdin"] || f.NArg() != 0 {
				return bad
			}
			return c.readFile(file)
		}
		if stdin && f.NArg() == 0 {
			return c.readText(input)
		}
		if !stdin && f.NArg() == 1 {
			return c.readText(strings.NewReader(f.Arg(0)))
		}
		return bad
	case "wait", "cancel", "status":
		if f.NArg() > 1 || (f.NArg() == 0 && c.Op == "wait") || (f.NArg() == 1 && f.Arg(0) == "") {
			return bad
		}
		c.ID = f.Arg(0)
		if c.Op == "status" && c.ID != "" {
			c.Op = "request_status"
		}
	default:
		if f.NArg() != 0 {
			return bad
		}
	}
	return nil
}

var examples = map[string]string{
	"init": "init [--via feishu]", "doctor": "doctor [--via feishu]", "config": "config [--json]",
	"status": "status [--agent 名称] [--session 会话] [req_...] （查看进度，不领取回复）", "channels": "channels [add|remove|set-default 渠道] [--json]",
	"logs": "logs [-n 50] [-f] [--agent codex]", "session": "session", "sessions": "sessions [--json]", "stop": "stop （停止整个服务）",
	"send": `send --to me "检查完成"  或  mazai send --to 张三 --file review.md`,
	"ask": `ask "是否继续？"  或  mazai ask --agent codex --json --stdin
仅发送给本人。任务开始时运行 mazai auth。若返回 grant_id，每轮沿用 --grant。`,
	"authorize": "auth [--renew] [--agent codex] （兼容 authorize）",
	"revoke":    "revoke [--ref 短编号 | --grant 临时对话编号 | --all]",
	"wait":      "wait [--wait 5m] req_...", "cancel": "cancel [req_...] （可选 Hook 使用 cancel --hook）",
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

func Run(ctx context.Context, args []string, version string) (int, error) {
	if len(args) == 0 || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(usage)
		return 0, nil
	}
	if args[0] == "--version" || args[0] == "version" {
		if len(args) == 2 && args[1] == "--json" {
			return 0, writeJSON(map[string]string{"version": version})
		}
		if len(args) != 1 {
			return 2, errors.New("用法  mazai --version")
		}
		fmt.Println("mazai", version)
		return 0, nil
	}
	cmd := command{machine: !isTerminal(os.Stdout) && args[0] != "session"}
	dir, err := homeDir()
	if err != nil {
		return cmd.fail(1, "HOME_UNAVAILABLE", err)
	}
	if args[0] == "_service" {
		err := serve(ctx, dir, []string{"--live"}, true)
		if err != nil {
			fmt.Println(err)
		}
		return 0, err
	}
	if args[0] == "serve" || args[0] == "demo" {
		if args[0] == "demo" && len(args) > 1 {
			if args[1] == "--help" || args[1] == "-h" {
				fmt.Println("mazai demo  启动离线演示，不连接 IM")
				return 0, nil
			}
			return 2, errors.New("用法  mazai demo")
		}
		return 0, serve(ctx, dir, args[1:], false)
	}
	if len(args) == 2 && args[0] == "cancel" && args[1] == "--hook" {
		id := hookSession(os.Stdin)
		if id == "" || id == "default" {
			return 0, nil
		}
		hookCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		_, _ = call(hookCtx, filepath.Join(dir, "bridge.sock"), bridge.Request{Op: "cancel", Session: id, Agent: "codex"})
		return 0, nil
	}

	if err := cmd.parse(args, os.Stdin); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		code := "INVALID_ARGUMENT"
		var failure commandError
		if errors.As(err, &failure) {
			code = failure.code
		}
		if strings.HasPrefix(err.Error(), bridge.AskSelfOnly) {
			code = bridge.AskSelfOnly
		}
		return cmd.fail(2, code, err)
	}
	err = cmd.execute(ctx, dir, version)
	if errors.Is(err, errReported) {
		return 1, nil
	}
	if err != nil {
		var failure commandError
		code := "COMMAND_FAILED"
		switch {
		case errors.As(err, &failure):
			code = failure.code
		case errors.Is(err, errOffline):
			code = "SERVICE_OFFLINE"
		case errors.Is(err, errLegacy):
			code = "UPGRADE_REQUIRED"
		}
		return cmd.fail(1, code, err)
	}
	return 0, nil
}

func (c command) execute(ctx context.Context, dir, version string) error {
	switch c.Op {
	case "session":
		if c.machine {
			return writeJSON(map[string]string{"session": c.Session})
		}
		fmt.Println(c.Session)
		return nil
	case "logs":
		return c.showLogs(ctx, dir)
	case "config":
		return showConfig(dir, c.machine)
	case "init", "doctor":
		return c.setup(ctx, dir)
	case "channels", "sessions":
		if c.action != "" {
			return c.setup(ctx, dir)
		}
		return showList(ctx, dir, c.Op, c.machine)
	}
	r := c.Request
	path := filepath.Join(dir, "bridge.sock")
	// Temporary grants only exist in the original service.
	if r.Op == "send" || r.Op == "authorize" || (r.Op == "ask" && r.Grant == "") {
		if err := ensureService(ctx, dir, r); err != nil {
			return err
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
	if (r.Op == "status" && (res.Code == "SESSION_NOT_ALLOWED" || res.Status == "running" && res.AuthorizationTTL == "")) || res.Code == "UNKNOWN_COMMAND" {
		return errLegacy
	}
	if err == nil && r.Op == "send" && res.Code == "AMBIGUOUS_RECIPIENT" && !c.machine && isTerminal(os.Stdin) {
		if dept := chooseDepartment(res.Candidates); dept != "" {
			r.Department = dept
			r.Via = res.Channel
			res, err = call(ctx, path, r)
		}
	}
	r.File, c.File = nil, nil // Never resend the file when waiting or cancelling.
	if err == nil && r.Op == "ask" && res.Status == "waiting" && r.Wait > 0 {
		// Keep stdout machine-readable and publish the recovery ID immediately.
		if c.machine {
			json.NewEncoder(os.Stderr).Encode(res)
		} else {
			fmt.Fprintln(os.Stderr, "等待引用回复", res.ID)
		}
		r.Op, r.ID, r.Text, r.Via = "wait", res.ID, "", res.Channel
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
		return err
	}
	return c.printResult(dir, version, res)
}
