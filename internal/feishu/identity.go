package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"mazai/internal/bridge"
	"mazai/internal/settings"
)

type binding = settings.Binding

type identity struct {
	Profile, AppID, Identity, TokenStatus string
	Available                             bool
	OnBehalfOf                            struct{ OpenID, UserName string }
}

var ErrChanged = errors.New("飞书应用或账号已变更，已暂停交互。请确认当前登录身份后在本机运行 mazai channels init feishu")
var errIdentity = errors.New("无法确认当前飞书身份，请检查 lark-cli 登录状态及钥匙串后运行 mazai doctor")

// Run unpinned to detect changes to the effective CLI profile. All IM operations
// themselves use the confirmed profile explicitly.
func (c *Client) who(ctx context.Context, role string) (identity, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	var id identity
	out, err := exec.CommandContext(ctx, c.bin, "whoami", "--as", role).Output()
	if err != nil || json.Unmarshal(out, &id) != nil || !id.Available || id.Identity != role ||
		!profileName.MatchString(id.Profile) || id.AppID == "" || (role == "user" && !openID.MatchString(id.OnBehalfOf.OpenID)) {
		return identity{}, errIdentity
	}
	return id, nil
}
func (u identity) binding() binding {
	return binding{Profile: u.Profile, AppID: u.AppID, Owner: u.OnBehalfOf.OpenID}
}

func Discover(ctx context.Context) (*Client, error) {
	bin, err := executable()
	if err != nil {
		return nil, errors.New("未发现可用的 IM 渠道，请在本机运行 mazai channels init feishu")
	}
	c := &Client{bin: bin}
	user, err := c.who(ctx, "user")
	if err != nil {
		return nil, err
	}
	bot, err := c.who(ctx, "bot")
	if err != nil {
		return nil, errors.New("飞书机器人身份不可用，请检查 lark-cli 的应用配置")
	}
	if bot.Profile != user.Profile || bot.AppID != user.AppID {
		return nil, errors.New("用户和机器人未使用同一飞书应用，拒绝启动")
	}
	c.bound = user.binding()
	c.name = user.OnBehalfOf.UserName
	c.refresh = user.TokenStatus == "needs_refresh"
	return c, nil
}

func (c *Client) Owner() string { return c.bound.Owner }
func (c *Client) Verify(ctx context.Context) error {
	u, err := c.who(ctx, "user")
	if err != nil {
		return err
	}
	if u.binding() != c.bound {
		return ErrChanged
	}
	return nil
}

// HasBinding checks the local record only. Doctor checks the current login.
func HasBinding(cfg settings.Config) (bool, error) {
	b, ok := cfg.Channels["feishu"]
	if ok && (!profileName.MatchString(b.Profile) || b.AppID == "" || !openID.MatchString(b.Owner)) {
		return false, errors.New("飞书绑定记录无效，请检查 ~/.mazai/config.json")
	}
	return ok, nil
}

func (c *Client) CheckBinding(dir string) (bool, error) {
	cfg, err := settings.Read(dir, "")
	if err != nil {
		return false, err
	}
	ok, err := HasBinding(cfg)
	if err != nil || !ok {
		return false, err
	}
	b := cfg.Channels[c.Name()]
	if b != c.bound {
		return false, ErrChanged
	}
	return true, nil
}

// Only channels init may replace a confirmed binding.
func (c *Client) Bind(ctx context.Context, dir string, replace bool, confirm func(string) bool) error {
	cfg, err := settings.Read(dir, "")
	if err != nil {
		return err
	}
	old, exists := cfg.Channels[c.Name()]
	if !exists || old != c.bound {
		if exists && !replace {
			return ErrChanged
		}
		label := fmt.Sprintf("飞书账号 %q（%s），应用 %q", c.name, c.bound.Owner, c.bound.AppID)
		if exists {
			label = "将替换原绑定。" + label
		}
		if !confirm(label) {
			return errors.New("未确认，保留原有状态")
		}
	} else if !replace {
		return nil
	}
	if err := c.Verify(ctx); err != nil {
		return err
	}
	if len(cfg.Channels) == 0 {
		cfg.Default = c.Name()
	}
	cfg.Channels[c.Name()] = c.bound
	return cfg.Save(dir)
}

// Preflight never starts a listener or sends a message. Do not report actual
// directory visibility or remote delivery based on a dry run.
func (c *Client) Doctor(ctx context.Context, dir string) (bridge.Diagnosis, error) {
	report := bridge.Diagnosis{Channel: c.Name(), Refresh: c.refresh, Checks: make(map[string]bool)}
	bound, err := c.CheckBinding(dir)
	if err != nil {
		return report, err
	}
	report.Bound = bound
	checks := []struct {
		label, role string
		args        []string
	}{
		{"search", "user", []string{"contact", "+search-user", "--as", "user", "--query", "mazai-preflight", "--exclude-external-users"}},
		{"send", "bot", []string{"im", "+messages-send", "--as", "bot", "--user-id", c.bound.Owner, "--text", "mazai-preflight"}},
		{"send_user", "user", []string{"im", "+messages-send", "--as", "user", "--user-id", c.bound.Owner, "--text", "mazai-preflight"}},
		{"reply", "bot", []string{"event", "consume", eventKey, "--as", "bot"}},
		{"group", "user", []string{"im", "+chat-search", "--as", "user", "--query", "mazai-preflight"}},
	}
	var failed bool
	for _, check := range checks {
		probe, cancel := context.WithTimeout(ctx, 15*time.Second)
		out, execErr := c.cmd(probe, append(check.args, "--dry-run")...).Output()
		cancel()
		var r struct {
			OK       bool
			Dry      bool `json:"dry_run"`
			Identity string
		}
		pass := execErr == nil && json.Unmarshal(out, &r) == nil && r.OK && r.Dry && r.Identity == check.role
		report.Checks[check.label] = pass
		failed = failed || !pass
	}
	if failed {
		return report, errors.New("请检查 lark-cli 授权和版本")
	}
	return report, c.Verify(ctx)
}
