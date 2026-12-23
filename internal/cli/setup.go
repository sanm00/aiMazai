package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mazai/internal/bridge"
	"mazai/internal/feishu"
)

type account interface {
	bridge.Channel
	Owner() string
	CheckBinding(string) (bool, error)
	bridge.IdentityVerifier
	Bind(context.Context, string, bool, func(string) bool) error
	Doctor(context.Context, string) error
}

type config struct {
	Default string `json:"default_channel"`
	Timeout string `json:"timeout"`
}

func readConfig(dir, file string) (config, time.Duration, error) {
	var cfg config
	optional := file == ""
	if optional {
		file = filepath.Join(dir, "config.json")
	}
	data, err := os.ReadFile(file)
	if err != nil && !(optional && os.IsNotExist(err)) {
		return cfg, 0, err
	}
	if err == nil {
		var keys map[string]json.RawMessage
		if json.Unmarshal(data, &keys) != nil || keys == nil || json.Unmarshal(data, &cfg) != nil {
			return cfg, 0, errors.New("配置格式错误，请参考 examples/config.example.json")
		}
		for k := range keys {
			if k == "feishu" {
				return cfg, 0, errors.New("旧版配置含 feishu 字段。请移除该字段或移走配置文件，再在本机确认自动识别的身份")
			}
			if k != "timeout" && k != "default_channel" {
				return cfg, 0, errors.New("配置仅支持 default_channel 和 timeout")
			}
		}
	}
	if cfg.Timeout == "" {
		cfg.Timeout = "24h"
	}
	t, err := time.ParseDuration(cfg.Timeout)
	if err != nil || t <= 0 || t > 24*time.Hour {
		return cfg, 0, errors.New("timeout 须大于 0 且不超过 24h")
	}
	return cfg, t, nil
}

func (cfg config) channel() string {
	if cfg.Default == "" {
		return "feishu"
	}
	return cfg.Default
}

func discover(ctx context.Context, cfg config) (account, error) {
	switch cfg.channel() {
	case "feishu":
		return feishu.Discover(ctx)
	default:
		return nil, errors.New("未支持指定的 IM 渠道")
	}
}

func lockService(dir string) (*os.File, error) {
	lock, err := os.OpenFile(filepath.Join(dir, "serve.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		lock.Close()
		return nil, errors.New("已有服务在运行，请先运行 mazai stop 或在前台终端输入 quit")
	}
	return lock, nil
}

func confirm(ctx context.Context) func(string) bool {
	return func(label string) bool {
		fmt.Printf("%s\n确认绑定到这台 Mac？输入 yes 确认，其他输入取消。\n", label)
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
	st, err := os.Stdin.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return errors.New("绑定和真实服务需要本机交互终端")
	}
	return nil
}

func setup(ctx context.Context, dir, op string) error {
	cfg, _, err := readConfig(dir, "")
	if err != nil {
		return err
	}
	ch, err := discover(ctx, cfg)
	if err != nil {
		return err
	}
	if op == "doctor" {
		return ch.Doctor(ctx, dir)
	}
	if err = terminal(); err != nil {
		return err
	}
	lock, err := lockService(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = ch.Bind(ctx, dir, true, confirm(ctx)); err != nil {
		return err
	}
	if err = ch.Doctor(ctx, dir); err != nil {
		return err
	}
	fmt.Println("本机身份已绑定。send 和 ask 会按需启动服务，有稳定会话 ID 时首次 ask 需确认，无 ID 时逐次确认。")
	return nil
}
