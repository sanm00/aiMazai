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
  mazai serve [--live] [--config FILE]         默认离线演示
  mazai send --to 姓名 [--department 部门] "正文"
  mazai ask [--timeout 24h] [--wait 30s] "问题"
  mazai wait [--wait 30s] req_...
  mazai cancel [req_...]                     省略 ID 则取消本会话等待
  mazai cancel --hook                        从 Codex Hook 读取会话名
  mazai session                              查看当前会话名

客户端支持 --session 会话名、--via 渠道。正文可用 --stdin 传入。
会话名默认读取 MAZAI_SESSION 或 CODEX_THREAD_ID，演示可省略。
`

func session() string {
	for _, key := range []string{"MAZAI_SESSION", "CODEX_THREAD_ID"} {
		if v := os.Getenv(key); v != "" {
			return v
		}
	}
	return "default"
}

func parse(args []string, input io.Reader) (bridge.Request, error) {
	r := bridge.Request{Op: args[0]}
	f := flag.NewFlagSet(r.Op, flag.ContinueOnError)
	f.StringVar(&r.Session, "session", session(), "本地会话名")
	f.StringVar(&r.Via, "via", "", "渠道名称")
	stdin := false
	if r.Op == "ask" || r.Op == "send" {
		f.BoolVar(&stdin, "stdin", false, "从标准输入读取正文")
	}
	if r.Op == "send" {
		f.StringVar(&r.To, "to", "", "接收人姓名、企业邮箱或 me")
		f.StringVar(&r.Department, "department", "", "部门关键词")
	}
	if r.Op == "ask" {
		f.DurationVar(&r.Timeout, "timeout", 0, "覆盖服务端有效期，最长 24h")
	}
	if r.Op == "ask" || r.Op == "wait" {
		f.DurationVar(&r.Wait, "wait", 30*time.Second, "本次等待时长，0 表示立即返回")
	}
	if err := f.Parse(args[1:]); err != nil {
		return r, err
	}
	bad := errors.New("命令参数错误，详见 mazai --help")
	if !bridge.SessionName.MatchString(r.Session) || r.Wait < 0 || r.Wait > 24*time.Hour {
		return r, bad
	}
	if r.Op == "ask" {
		supplied := false
		f.Visit(func(fl *flag.Flag) {
			if fl.Name == "timeout" {
				supplied = true
			}
		})
		if supplied && (r.Timeout <= 0 || r.Timeout > 24*time.Hour) {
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
	case "session":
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
	if args[0] == "init" || args[0] == "doctor" {
		if len(args) != 1 {
			return 2, errors.New("init 和 doctor 无需参数")
		}
		return 0, setup(ctx, dir, args[0])
	}
	if args[0] == "serve" {
		return 0, serve(ctx, dir, args[1:])
	}
	if len(args) == 2 && args[0] == "cancel" && args[1] == "--hook" {
		id := hookSession(os.Stdin)
		if id == "" {
			return 0, nil
		}
		if name := os.Getenv("MAZAI_SESSION"); name != "" {
			id = name
		}
		hookCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
		defer cancel()
		_, _ = call(hookCtx, filepath.Join(dir, "bridge.sock"), bridge.Request{Op: "cancel", Session: id})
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
	res, err := call(ctx, path, r)
	if err == nil && r.Op == "ask" && res.Status == "waiting" && r.Wait > 0 {
		// Keep stdout machine-readable and publish the recovery ID immediately.
		json.NewEncoder(os.Stderr).Encode(res)
		r.Op, r.ID, r.Text = "wait", res.ID, ""
		res, err = call(ctx, path, r)
	}
	if ctx.Err() != nil && (r.Op == "ask" || r.Op == "wait") {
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
