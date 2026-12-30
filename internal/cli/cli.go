// Package cli implements the local client, service and account setup.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"mazai/internal/agent/codex"
	"mazai/internal/bridge"
)

const usage = `AI 马仔 · Mazai
用法  mazai <命令> [选项]

快速开始
  init                       初始化马仔核心环境
  status                     查看服务及当前连接
  config                     查看脱敏配置
  doctor [--via 渠道]          预检环境和账号，不发送消息

消息交互
  send --to me [--one-way] "正文"  默认连接当前会话，--one-way 仅单向发送
  send --to 收件人 "正文"     以本人身份单向发送给同事
  send --group 群名或群ID [--at 成员] "正文"  以本人身份单向发送群消息
  send --to 收件人 --file 路径  常见图片直接展示，其他文件作为附件
  connect [--agent 名称]     连接本机正在执行的会话，自动通知本人并接收引用回复
  disconnect [--ref 编号|--all] 撤销授权并断开连接，不中止本地任务
  sessions                   查看授权、连接状态和到期时间

宿主管理
  agents                     查看支持的宿主和初始化状态
  agents init codex          安装 Codex 插件和共享 Skill
  agents init dsh            检查 DSH 并安装共享 Skill 和插件
  agents init codex dsh      同时初始化两个宿主

渠道管理
  channels                   查看支持的渠道、绑定与监听状态
  channels init feishu       检查并安装飞书 CLI，登录、绑定并预检
  channels remove 渠道        移除本地绑定
  channels set-default 渠道   设置默认渠道

服务管理
  logs [-n 50] [-f]          查看服务日志，可用 --agent 过滤
  stop                       停止整个服务并断开连接
  serve --live               前台运行真实服务
  demo                       本机离线演示

选项  --via 单次指定渠道    --json 结构化输出    --version 版本    --help 帮助
操作示例及参数见 mazai <命令> --help。所有选项放在正文或编号前。
`

// Never choose one host by precedence when a nested shell inherited both IDs.
func currentHost() (string, string) {
	codex, dsh := os.Getenv("CODEX_THREAD_ID"), os.Getenv("DSH_SESSION_ID")
	switch {
	case codex == "" && bridge.SessionName.MatchString(dsh):
		return "deepseek", dsh
	case dsh == "" && bridge.SessionName.MatchString(codex):
		return "codex", codex
	}
	return "unknown", "default"
}

func canonicalAgent(name string) string {
	name = strings.ToLower(name)
	if name == "dsh" {
		return "deepseek"
	}
	return name
}

type command struct {
	bridge.Request
	machine bool
	assets  fs.FS
	hosts   map[string]bool
	action  string
	lines   int
	follow  bool
}

func (c *command) parse(args []string, input io.Reader) error {
	c.Op = args[0]
	args = args[1:]
	if (c.Op == "channels" || c.Op == "agents") && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		c.action, args = args[0], args[1:]
		if len(args) > 1 && args[len(args)-1] == "--json" {
			args = append([]string{"--json"}, args[:len(args)-1]...)
		}
	}
	f := flag.NewFlagSet(c.Op, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.BoolVar(&c.machine, "json", c.machine, "结构化输出")
	host, id := currentHost()
	switch c.Op {
	case "init", "doctor", "config", "channels", "sessions", "agents", "stop":
	case "logs":
		f.IntVar(&c.lines, "n", 50, "最近多少行，0 到 10000")
		f.BoolVar(&c.follow, "f", false, "持续查看新日志")
		f.BoolVar(&c.follow, "follow", false, "持续查看新日志")
		f.StringVar(&c.Agent, "agent", "", "只看指定 Agent 的日志")
	case "connect", "disconnect", "send", "status":
		f.StringVar(&c.Agent, "agent", host, "调用方名称，例如 codex、deepseek")
		if c.Op != "send" {
			f.StringVar(&c.Session, "session", "", "已有会话 ID，Codex 和 DeepSeek Harness 自动识别")
		}
	default:
		return errors.New("未知命令，详见 mazai --help")
	}
	switch c.Op {
	case "doctor", "send", "connect", "disconnect", "status":
		f.StringVar(&c.Via, "via", "", "指定 IM 渠道")
	}
	var stdin bool
	var file string
	if c.Op == "send" {
		f.BoolVar(&c.OneWay, "one-way", false, "给本人仅单向发送，不建立回复连接")
		f.BoolVar(&stdin, "stdin", false, "从标准输入读取正文，超过 16 KiB 自动转 Markdown 文件")
		f.StringVar(&file, "file", "", "本地图片或文件，不能同时传正文或 --stdin")
		f.StringVar(&c.Group, "group", "", "群全名或群 ID，仅单向发送，与 --to 互斥")
		f.Func("at", "按群内姓名或 open_id @ 成员，可重复指定，仅限 16 KiB 以内的群聊正文", func(value string) error {
			c.Mentions = append(c.Mentions, strings.TrimSpace(value))
			return nil
		})
		f.StringVar(&c.To, "to", "", "收件人姓名、企业邮箱或 me")
		f.StringVar(&c.Department, "department", "", "部门关键词，仅用于同事消歧")
	}
	if c.Op == "disconnect" {
		f.BoolVar(&c.All, "all", false, "撤销全部授权并断开连接")
		f.StringVar(&c.Ref, "ref", "", "sessions 中的授权编号")
	}
	f.Usage = func() {}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Println("用法  mazai " + examples[c.Op])
			f.SetOutput(os.Stdout)
			f.PrintDefaults()
			return err
		}
		return err
	}
	bad := errors.New("用法  mazai " + examples[c.Op])
	seen := map[string]bool{}
	f.Visit(func(v *flag.Flag) { seen[v.Name] = true })
	if seen["ref"] && c.Ref == "" || seen["via"] && c.Via == "" || seen["session"] && c.Session == "" {
		return bad
	}
	if c.All || c.Ref != "" {
		if seen["session"] || seen["agent"] || seen["via"] || c.All && c.Ref != "" {
			return bad
		}
		c.Session = "default"
	}
	if (c.Op == "disconnect" || c.Op == "status") && seen["session"] && !seen["agent"] {
		c.Agent = "unknown"
	}
	if f.Lookup("agent") != nil && c.Op != "logs" {
		c.Agent = canonicalAgent(c.Agent)
		if !bridge.AgentName.MatchString(c.Agent) {
			return errors.New("Agent 名称必须以英文字母开头，最长 32 字符")
		}
		if c.Session == "" {
			c.Session = "default"
			if c.Agent == host && (c.Op != "send" || c.MayConnect()) {
				c.Session = id
			}
		}
		if c.Op == "connect" && c.Agent == "deepseek" && (host != "deepseek" || c.Session != id) {
			return commandError{"SESSION_REQUIRED", errors.New("请在当前 DeepSeek Harness 会话中连接，不能指定其他会话")}
		}
		if !bridge.SessionName.MatchString(c.Session) {
			return bad
		}
	}
	switch c.Op {
	case "agents":
		if c.action == "" && f.NArg() == 0 {
			return nil
		}
		if c.action != "init" || f.NArg() == 0 {
			return bad
		}
		c.hosts = make(map[string]bool)
		for _, arg := range f.Args() {
			host := canonicalAgent(arg)
			if host != "codex" && host != "deepseek" {
				return bad
			}
			c.hosts[host] = true
		}
	case "logs":
		c.Agent = canonicalAgent(c.Agent)
		if c.lines < 0 || c.lines > 10000 || f.NArg() != 0 || seen["agent"] && !bridge.AgentName.MatchString(c.Agent) {
			return bad
		}
	case "channels":
		if c.action == "" && f.NArg() == 0 {
			return nil
		}
		if (c.action != "init" && c.action != "remove" && c.action != "set-default") || f.NArg() != 1 || f.Arg(0) == "" {
			return bad
		}
		c.Via = f.Arg(0)
	case "send":
		if seen["at"] && (seen["file"] || !c.ValidMentions()) {
			return commandError{"INVALID_MENTION", errors.New(messages["INVALID_MENTION"])}
		}
		if seen["group"] {
			if seen["one-way"] || seen["to"] || seen["department"] || strings.TrimSpace(c.Group) == "" {
				return bad
			}
		} else if strings.TrimSpace(c.To) == "" || c.Department != "" && c.To == "me" {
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
	default:
		if f.NArg() != 0 {
			return bad
		}
	}
	return nil
}

var examples = map[string]string{
	"init": "init [--json]", "doctor": "doctor [--via feishu]", "config": "config [--json]",
	"status": "status [--agent 名称] [--session 会话]", "agents": "agents [init codex | init dsh | init codex dsh] [--json]", "channels": "channels [init feishu | remove 渠道 | set-default 渠道] [--json]",
	"logs": "logs [-n 50] [-f] [--agent codex]", "sessions": "sessions [--json]", "stop": "stop （停止整个服务）",
	"send":    `send --to me [--one-way] --stdin  或  mazai send --to 张三 --file review.md  或  mazai send --group 研发组 --at 张三 --at 李四 "检查完成"`,
	"connect": "connect [--agent codex|deepseek] [--session 会话]", "disconnect": "disconnect [--session 会话 [--agent 名称] | --ref 编号 | --all]",
}

func Run(ctx context.Context, args []string, version string, assets fs.FS) (int, error) {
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
	if args[0] == "_prompt" {
		if len(args) == 2 {
			nativePrompt(ctx, args[1], os.Stdin)
		}
		return 0, nil
	}
	cmd := command{machine: !isTerminal(os.Stdout), assets: assets}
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
	if err := cmd.parse(args, os.Stdin); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0, nil
		}
		code := "INVALID_ARGUMENT"
		var failure commandError
		if errors.As(err, &failure) {
			code = failure.code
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
		}
		return cmd.fail(1, code, err)
	}
	return 0, nil
}

func (c command) execute(ctx context.Context, dir, version string) error {
	switch c.Op {
	case "agents":
		if c.action == "init" {
			return c.installHosts(ctx, dir)
		}
		return c.showAgents(ctx, filepath.Dir(dir))
	case "logs":
		return c.showLogs(ctx, dir)
	case "config":
		return showConfig(dir, c.machine)
	case "init":
		return c.initCore()
	case "doctor":
		return c.setup(ctx, dir)
	case "channels", "sessions":
		if c.action != "" {
			return c.setup(ctx, dir)
		}
		return showList(ctx, dir, c.Op, c.machine)
	}
	r := c.Request
	if r.Agent == "codex" && r.MayConnect() {
		r.AgentBinDir = codex.BinDir()
	}
	path := filepath.Join(dir, "bridge.sock")
	if r.Op == "connect" || r.Op == "send" && r.To == "me" && !r.OneWay {
		if _, ok := agentAdapters[r.Agent]; !ok {
			return commandError{"AGENT_UNSUPPORTED", errors.New(messages["AGENT_UNSUPPORTED"])}
		}
		if r.Session == "default" {
			return commandError{"SESSION_REQUIRED", errors.New(messages["SESSION_REQUIRED"])}
		}
	}
	if r.Op == "send" || r.Op == "connect" {
		if err := ensureService(ctx, dir, r); err != nil {
			return err
		}
	}
	res, err := call(ctx, path, r)
	if errors.Is(err, errOffline) && (r.Op == "status" || r.Op == "stop") {
		res.Status = "stopped"
		err = nil
	}
	if err == nil && r.Op == "send" && res.Code == "AMBIGUOUS_RECIPIENT" && !c.machine && isTerminal(os.Stdin) {
		if dept := chooseDepartment(res.Candidates); dept != "" {
			r.Department = dept
			r.Via = res.Channel
			res, err = call(ctx, path, r)
		}
	}
	if err != nil {
		return err
	}
	if r.Agent == "deepseek" && res.Code == "AGENT_UNAVAILABLE" {
		return commandError{res.Code, errors.New("无法连接当前 DeepSeek Harness 会话，请检查桥接插件版本和 mazai agents 状态，升级后需重启宿主")}
	}
	return c.printResult(dir, version, res)
}
