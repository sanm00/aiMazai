package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"mazai/internal/bridge"
	"mazai/internal/settings"
)

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}

func writeJSON(v any) error { return json.NewEncoder(os.Stdout).Encode(v) }

type commandError struct {
	code string
	error
}

var errReported = errors.New("diagnostic already printed")

func (c command) fail(exit int, code string, err error) (int, error) {
	if c.machine {
		return exit, writeJSON(bridge.Result{Status: "error", Code: code, Message: err.Error()})
	}
	return exit, err
}

func safeText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) || r == '\n' || r == '\t' {
			return r
		}
		return -1
	}, s)
}

func mask(s string) string {
	if s == "" {
		return ""
	}
	if len(s) < 10 {
		return "****"
	}
	return "****" + s[len(s)-4:]
}

func showConfig(dir string, machine bool) error {
	cfg, _, err := settings.Read(dir, "")
	if err != nil {
		return err
	}
	names := make([]string, 0, len(cfg.Channels))
	for name, b := range cfg.Channels {
		b.AppID, b.Owner = mask(b.AppID), mask(b.Owner)
		cfg.Channels[name] = b
		names = append(names, name)
	}
	cfg.Default = cfg.Channel()
	path := filepath.Join(dir, "config.json")
	if machine {
		return writeJSON(struct {
			File string `json:"file"`
			settings.Config
		}{path, cfg})
	}
	fmt.Printf("配置文件    %s\n默认渠道    %s\n请求时限    %s\n授权有效期  %s\n", path, cfg.Default, cfg.Timeout, cfg.AuthorizationTTL)
	sort.Strings(names)
	for _, name := range names {
		b := cfg.Channels[name]
		fmt.Printf("\n%s\n  Profile   %q\n  App ID    %q\n  Owner     %q\n", name, b.Profile, b.AppID, b.Owner)
	}
	return nil
}

func showStatus(dir, version string, res bridge.Result, machine bool) error {
	cfg, _, err := settings.Read(dir, "")
	if err != nil {
		return err
	}
	bound, listening := 0, 0
	for _, row := range channels(cfg, res) {
		if row.Binding == "bound" {
			bound++
		}
		if row.Status == "listening" {
			listening++
		}
	}
	if res.Stats == nil {
		res.Stats = &bridge.Stats{}
	}
	if res.Authorized == nil {
		res.Authorized = new(bool)
	}
	path := filepath.Join(dir, "config.json")
	if machine {
		return writeJSON(struct {
			bridge.Result
			Version        string `json:"version"`
			Config         string `json:"config_file"`
			Default        string `json:"default_channel"`
			Bound          int    `json:"bound_channels"`
			ListeningCount int    `json:"listening_channels"`
		}{res, version, path, cfg.Channel(), bound, listening})
	}
	fmt.Printf("AI 马仔 %s\n服务        %s", version, res.Status)
	if res.Status == "running" {
		fmt.Printf("  %s  %s", res.Channel, time.Duration(res.Uptime)*time.Second)
	}
	fmt.Printf("\n配置文件    %s\n默认渠道    %s\n渠道        已绑定 %d，监听中 %d\n会话        有效授权 %d，等待 %d\n", path, cfg.Channel(), bound, listening, res.AuthorizedSessions, res.Waiting)
	if res.Status == "stopped" {
		if bound == 0 {
			fmt.Println("请在本机运行 mazai init 绑定渠道")
		} else {
			fmt.Println("下次调用 auth、send 或 ask 时自动启动")
		}
		return nil
	}
	fmt.Printf("当前会话    %s  ", res.Agent)
	if *res.Authorized && res.Lifetime != nil {
		fmt.Printf("%s  已授权至 %s，剩余 %s\n", res.Ref, res.ExpiresAt.Format(time.RFC3339), time.Duration(res.RemainingSeconds)*time.Second)
	} else {
		fmt.Println("无可复用授权")
	}
	return nil
}

var messages = map[string]string{
	"FILE_UNSUPPORTED":       "当前渠道不支持文件消息",
	"INVALID_FILE":           "文件或文件名无效",
	"FILE_TOO_LARGE":         "内容超过渠道文件大小限制，未发送",
	"FILE_UPLOAD_FAILED":     "文件上传未确认，未发送消息，请检查应用的文件上传权限",
	"AUTH_EXPIRED":           "会话授权已到期，等待已结束",
	"ASK_DENIED":             "本机已拒绝授权",
	"ASK_TIMEOUT":            "本机授权超时",
	"ASK_PROMPT_UNAVAILABLE": "无法显示本机授权弹窗",
	"UNKNOWN_GRANT":          "临时对话不存在、已结束或已过期",
	"ASK_IN_PROGRESS":        "已有提问或授权正在进行，请勿重复发起",
	"RESUME_DENIED":          "无法接续等待，请检查服务和请求编号",
	"SESSION_REQUIRED":       "需要稳定的会话标识",
	"REQUEST_ID_REQUIRED":    "请指定请求编号",
	"UNKNOWN_REQUEST":        "请求不存在或已失效",
	"UNKNOWN_REF":            "授权短编号不存在或已失效",
	"INVALID_REF":            "请输入至少六位授权短编号",
	"AMBIGUOUS_REF":          "短编号不唯一，请提供更长的编号",
	"CHANNEL_UNAVAILABLE":    "指定渠道不可用，不会切换到其他渠道",
	"RECIPIENT_NOT_FOUND":    "未匹配到收件人，请核对姓名或企业邮箱",
	"REFINE_RECIPIENT":       "匹配结果过多，请使用精确的企业邮箱",
	"SUBSCRIPTION_FAILED":    "消息订阅未就绪，请检查机器人权限",
	"SEARCH_FAILED":          "查询失败，请检查登录和通讯录权限",
	"AMBIGUOUS_RECIPIENT":    "收件人重名，请用 --department 限定部门",
	"SEND_UNCONFIRMED":       "发送结果未知，请核实后再操作，切勿直接重发",
	"IDENTITY_UNVERIFIED":    "无法确认账号，请运行 mazai doctor",
}

func (c command) printResult(dir, version string, res bridge.Result) error {
	media := "文件"
	if res.ImageSent {
		media = "图片"
	}
	if res.Status == "error" {
		res.Message = messages[res.Code]
		if res.Message == "" {
			res.Message = "操作失败，请检查参数、服务和授权状态"
		}
		if res.Delivery == "uncertain" && res.Code != "SEND_UNCONFIRMED" {
			res.Message += "。发送结果未知，请先核实，勿直接重发"
		}
		if res.FileSent {
			res.Message = media + "已发送，请勿重复发送。" + res.Message
		}
		if c.machine {
			if err := writeJSON(res); err != nil {
				return err
			}
		} else {
			fmt.Fprintf(os.Stderr, "%s (%s)\n", res.Message, res.Code)
		}
		return errReported
	}
	if c.Op == "status" {
		return showStatus(dir, version, res, c.machine)
	}
	if c.machine {
		return writeJSON(res)
	}
	if res.Demo {
		fmt.Print("[离线演示] ")
	}
	if c.Op == "request_status" {
		fmt.Println("请求       ", res.ID)
		if res.Deadline != nil {
			fmt.Println("回复截止   ", res.Deadline.Format(time.RFC3339))
			if res.ReconnectUntil != nil {
				fmt.Println("接续截止   ", res.ReconnectUntil.Format(time.RFC3339))
			} else {
				fmt.Println("等待进程    已连接")
			}
		}
	}
	if res.Delivery == "uncertain" {
		fmt.Println("发送结果未知，请先核实，勿直接重发")
	}
	if res.FileSent && (res.Status == "cancelled" || res.Status == "expired") {
		fmt.Print(media + "已发送，等待")
	}
	switch res.Status {
	case "authorized":
		fmt.Printf("已授权  %s", res.Channel)
		if res.Lifetime != nil {
			fmt.Printf("  到期 %s", res.ExpiresAt.Format(time.RFC3339))
		}
		fmt.Println()
		if res.Grant != "" {
			fmt.Println("本次对话的提问、接续、查询与取消均加 --grant", res.Grant, "，请勿分享")
		}
	case "sent":
		if res.FileSent {
			fmt.Println(media+"已发送至", res.Channel)
			if res.NotificationOnly {
				fmt.Println("未建立回复等待")
			}
		} else if res.NotificationOnly {
			fmt.Println("已通知本人，未建立回复等待")
		} else {
			fmt.Println("已发送至", res.Channel)
		}
	case "replied":
		fmt.Println(safeText(res.Content))
		if res.Ended {
			fmt.Println("对话已结束")
		}
	case "reply_ready":
		fmt.Println("已收到回复，尚未领取")
	case "waiting":
		if c.Op == "request_status" {
			fmt.Println("等待本人引用回复")
		} else {
			fmt.Println("等待中，请在 30 秒内接续  mazai wait", res.ID)
		}
	case "cancelled":
		fmt.Println("已取消")
	case "revoked":
		fmt.Println("已撤销授权")
	case "expired":
		fmt.Println("请求已过期")
	case "stopped":
		fmt.Println("服务已停止")
	case "consumed":
		fmt.Println("回复已被取走")
	default:
		fmt.Println(res.Status)
	}
	return nil
}

func chooseDepartment(candidates []bridge.Candidate) string {
	for i, v := range candidates {
		fmt.Fprintf(os.Stderr, "%d. %q  %q\n", i+1, v.Name, v.Department)
	}
	fmt.Fprint(os.Stderr, "输入收件人序号，其他输入取消发送  ")
	var n int
	if _, err := fmt.Fscanln(os.Stdin, &n); err != nil || n < 1 || n > len(candidates) {
		return ""
	}
	return candidates[n-1].Department
}
