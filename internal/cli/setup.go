package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"mazai/internal/bridge"
	"mazai/internal/feishu"
	"mazai/internal/settings"
)

type account interface {
	bridge.Channel
	Owner() string
	CheckBinding(string) (bool, error)
	bridge.IdentityVerifier
	Bind(context.Context, string, bool, func(string) bool) error
	Doctor(context.Context, string) (bridge.Diagnosis, error)
}

// Listing an adapter must not load credentials, contact its provider or start a service.
type adapter struct {
	name         string
	capabilities []string
	maxFileBytes int
	bound        func(settings.Config) (bool, error)
	open         func(context.Context) (account, error)
}

var adapters = []adapter{
	{name: "feishu", capabilities: []string{"send", "reply", "search", "file", "group", "mention"}, maxFileBytes: feishu.MaxFileBytes, bound: feishu.HasBinding,
		open: func(ctx context.Context) (account, error) { return feishu.Discover(ctx) }},
}

func discover(ctx context.Context, name string) (account, error) {
	for _, a := range adapters {
		if name == a.name {
			return a.open(ctx)
		}
	}
	return nil, commandError{"CHANNEL_UNAVAILABLE", errors.New("未支持指定的 IM 渠道")}
}

var errRunning = errors.New("已有服务在运行，请先运行 mazai stop 或在前台终端输入 quit")

func lockService(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "serve.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		lock.Close()
		return nil, errRunning
	}
	return lock, nil
}

func confirm(ctx context.Context) func(string) bool {
	return func(label string) bool {
		fmt.Fprintf(os.Stderr, "%s\n输入 yes 确认，其他输入取消。\n", label)
		answer := make(chan bool, 1)
		go func() {
			line, err := bufio.NewReader(os.Stdin).ReadString('\n')
			answer <- err == nil && strings.TrimSpace(line) == "yes"
		}()
		select {
		case <-ctx.Done():
			return false
		case yes := <-answer:
			return yes
		}
	}
}

func terminal() error {
	if !isTerminal(os.Stdin) {
		return errors.New("绑定和真实服务需要本机交互终端")
	}
	return nil
}

func (c command) setup(ctx context.Context, dir string) error {
	running := false
	if c.Op != "doctor" {
		// Never change an account under a running subscription.
		lock, err := lockService(dir)
		if err == nil {
			defer lock.Close()
		} else if c.action == "init" && errors.Is(err, errRunning) {
			running = true
		} else {
			return err
		}
	}
	cfg, err := settings.Read(dir, "")
	if err != nil {
		return err
	}
	name := c.Via
	if name == "" {
		name = cfg.Channel()
	}
	if c.action == "remove" || c.action == "set-default" {
		return c.manage(ctx, dir, cfg, name)
	}
	initFeishu := c.action == "init" && name == "feishu"
	if initFeishu {
		bound, err := feishu.HasBinding(cfg)
		if err != nil {
			return err
		}
		if !bound {
			if running {
				return errRunning
			}
			if err = terminal(); err != nil {
				return err
			}
		}
		if !running {
			if err = feishu.EnsureCLI(ctx, dir); err != nil {
				return err
			}
		}
	}
	ch, err := discover(ctx, name)
	if err != nil && initFeishu && !running && cfg.Channels[name].Owner == "" && ctx.Err() == nil {
		if err = feishu.Login(ctx); err != nil {
			return err
		}
		ch, err = discover(ctx, name)
	}
	if err != nil {
		return err
	}
	if c.action == "init" {
		bound, err := ch.CheckBinding(dir)
		if err != nil && !errors.Is(err, feishu.ErrChanged) {
			return err
		}
		if !bound {
			if running {
				return errRunning
			}
			if err = terminal(); err != nil {
				return err
			}
			if err = ch.Bind(ctx, dir, true, confirm(ctx)); err != nil {
				return err
			}
		}
	}
	report, err := ch.Doctor(ctx, dir)
	if c.machine {
		out := struct {
			bridge.Diagnosis
			Status  string `json:"status"`
			Code    string `json:"code,omitempty"`
			Message string `json:"message,omitempty"`
		}{Diagnosis: report, Status: "ok"}
		if c.Op != "doctor" {
			out.Status = "bound"
		}
		if err != nil {
			out.Status, out.Code, out.Message = "error", "PREFLIGHT_FAILED", err.Error()
			err = errReported
		}
		if writeErr := writeJSON(out); writeErr != nil {
			return writeErr
		}
		return err
	}
	if report.Bound {
		fmt.Println("本机身份已绑定", name)
	} else {
		fmt.Println("尚未绑定，请在本机运行 mazai channels init feishu")
	}
	if report.Refresh {
		fmt.Println("用户令牌待刷新，查找收件人或向同事和群聊发送消息可能需要重新登录")
	}
	for _, key := range []string{"search", "send", "send_user", "reply", "group"} {
		if pass, ok := report.Checks[key]; ok {
			if pass {
				fmt.Println(key, "预检通过")
			} else {
				fmt.Println(key, "预检失败")
			}
		}
	}
	return err
}

func (c command) manage(ctx context.Context, dir string, cfg settings.Config, name string) error {
	var available bool
	for _, a := range adapters {
		if a.name == name {
			ok, err := a.bound(cfg)
			if err != nil {
				return err
			}
			available = ok
		}
	}
	if !available {
		return commandError{"CHANNEL_UNAVAILABLE", errors.New("渠道未绑定或不支持，请查看 mazai channels")}
	}
	state := "default_set"
	if c.action == "remove" {
		if cfg.Channel() == name && len(cfg.Channels) > 1 {
			return errors.New("请先指定其他默认渠道")
		}
		if err := terminal(); err != nil {
			return err
		}
		if !confirm(ctx)("移除本机渠道绑定 " + name + "，不会注销 IM 账号。") {
			return errors.New("未确认，保留原有绑定")
		}
		delete(cfg.Channels, name)
		if len(cfg.Channels) == 0 {
			cfg.Default = ""
		}
		state = "removed"
	} else {
		cfg.Default = name
	}
	if err := cfg.Save(dir); err != nil {
		return err
	}
	if c.machine {
		return writeJSON(bridge.Result{Status: state, Channel: name})
	}
	if state == "removed" {
		fmt.Println("已移除本地绑定", name)
	} else {
		fmt.Println("默认渠道已设置为", name)
	}
	return nil
}
