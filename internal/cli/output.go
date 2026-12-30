package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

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
	cfg, err := settings.Read(dir, "")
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
	fmt.Printf("配置文件    %s\n默认渠道    %s\n授权有效期  %s\n空闲超时    %s\n", path, cfg.Default, cfg.AuthorizationTTL, cfg.IdleTimeout)
	sort.Strings(names)
	for _, name := range names {
		b := cfg.Channels[name]
		fmt.Printf("\n%s\n  Profile   %q\n  App ID    %q\n  Owner     %q\n", name, b.Profile, b.AppID, b.Owner)
	}
	return nil
}

func showStatus(dir, version string, res bridge.Result, machine bool) error {
	cfg, err := settings.Read(dir, "")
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
	fmt.Printf("\n配置文件    %s\n默认渠道    %s\n渠道        已绑定 %d，监听中 %d\n会话        已授权 %d\n", path, cfg.Channel(), bound, listening, res.AuthorizedSessions)
	if res.Status == "stopped" {
		if bound == 0 {
			fmt.Println("请在本机运行 mazai channels init feishu 绑定渠道")
		} else {
			fmt.Println("下次调用 connect 或 send 时自动启动")
		}
		return nil
	}
	fmt.Printf("当前会话    %s  ", res.Agent)
	if res.SessionAuthorized && res.Lifetime != nil {
		if !*res.Authorized {
			fmt.Print("未连接，已保留授权  ")
		}
		fmt.Printf("%s  已授权至 %s，剩余 %s\n", res.Ref, res.ExpiresAt.Format(time.RFC3339), time.Duration(res.RemainingSeconds)*time.Second)
		if res.IdleExpiresAt != nil {
			fmt.Printf("空闲断开    %s\n", res.IdleExpiresAt.Format(time.RFC3339))
		}
	} else {
		fmt.Println("无可复用授权")
	}
	return nil
}

var messages = map[string]string{
	"AGENT_UNSUPPORTED":          "该 Agent 暂不支持远程连接。仅单向发送给本人请明确使用 send --to me --one-way",
	"AGENT_UNAVAILABLE":          "无法启动 Agent 接口，请确认已安装兼容的 CLI 和正确的会话 ID",
	"SESSION_UNAVAILABLE":        "无法读取已有会话或队列，未创建新会话",
	"ACTIVE_TURN_REQUIRED":       "请在当前任务执行期间连接，不能转发已完成的历史回答或接入已有队列",
	"SESSION_CHANGED":            "会话在授权期间发生变化，未接通",
	"ALREADY_CONNECTED":          "已连接或正在授权，不重复接通",
	"CONNECT_UNAVAILABLE":        "当前渠道不支持远程连接",
	"GROUP_UNSUPPORTED":          "当前渠道不支持群发送",
	"INVALID_RECIPIENT":          "请指定一个收件人或群聊",
	"GROUP_NOT_FOUND":            "未找到完全匹配的群聊，请核对群全名或群 ID",
	"GROUP_ID_REQUIRED":          "群名重名或搜索结果不完整，请指定准确的群 ID",
	"GROUP_UNAVAILABLE":          "无法确认是有效的内部群，已停止发送",
	"GROUP_LOOKUP_FAILED":        "无法查询群聊，请检查本人登录状态和群读取权限",
	"INVALID_MENTION":            "--at 仅支持指定内部群成员和不超过 16 KiB 的正文，不支持附件或 @所有人",
	"MEMBER_LOOKUP_FAILED":       "无法完整查询群成员，请检查群成员读取权限，未发送",
	"MEMBER_NOT_FOUND":           "未找到指定群成员，请核对群内姓名或 open_id，未发送",
	"AMBIGUOUS_MEMBER":           "群内有同名成员，请用 --at 指定准确的 open_id，未发送",
	"INLINE_MENTION":             "正文含飞书 <at> 标签，请只通过 --at 指定成员，未发送",
	"FILE_UNSUPPORTED":           "当前渠道不支持文件消息",
	"INVALID_FILE":               "文件或文件名无效",
	"FILE_TOO_LARGE":             "内容超过渠道文件大小限制，未发送",
	"FILE_UPLOAD_FAILED":         "文件上传未确认，未发送消息，请检查应用的文件上传权限",
	"CONNECT_DENIED":             "本机已拒绝授权",
	"CONNECT_TIMEOUT":            "本机授权超时",
	"CONNECT_PROMPT_UNAVAILABLE": "无法显示本机授权弹窗",
	"SESSION_REQUIRED":           "需要稳定的会话标识。仅单向发送给本人请明确使用 send --to me --one-way",
	"UNKNOWN_SESSION":            "会话未连接或授权已失效，请用 mazai sessions 核对",
	"AMBIGUOUS_SESSION":          "多个 Agent 使用相同会话 ID，请指定 --agent，断开时也可用 --ref",
	"UNKNOWN_REF":                "授权短编号不存在或已失效",
	"CHANNEL_UNAVAILABLE":        "指定渠道不可用，不会切换到其他渠道",
	"RECIPIENT_NOT_FOUND":        "未匹配到收件人，请核对姓名或企业邮箱",
	"REFINE_RECIPIENT":           "匹配结果过多，请使用精确的企业邮箱",
	"SUBSCRIPTION_FAILED":        "消息订阅未就绪，请检查机器人权限",
	"SEARCH_FAILED":              "查询失败，请检查登录和通讯录权限",
	"AMBIGUOUS_RECIPIENT":        "收件人重名，请用 --department 限定部门",
	"SEND_UNCONFIRMED":           "发送结果未知，请核实后再操作，切勿直接重发",
	"IDENTITY_UNVERIFIED":        "无法确认账号，请运行 mazai doctor",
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
	switch res.Status {
	case "connected":
		fmt.Printf("已连接 %s  %s，有效至 %s\n", res.Agent, res.Ref, res.ExpiresAt.Format(time.RFC3339))
	case "disconnected":
		fmt.Println("已撤销授权并断开远程连接")
	case "sent":
		if res.Authorized != nil && *res.Authorized {
			fmt.Printf("已发送，可引用回复至原会话 %s，授权至 %s\n", res.Ref, res.ExpiresAt.Format(time.RFC3339))
		} else if res.Authorized != nil {
			fmt.Println("已发送，连接已断开，无法回复")
		} else if res.FileSent {
			fmt.Println(media + "已发送")
		} else {
			fmt.Println("已发送")
		}
	case "stopped":
		fmt.Println("服务已停止")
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
