package feishu

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

// Only persist non-secret identifiers. User names may change independently.
type binding struct {
	Profile string `json:"profile"`
	AppID   string `json:"app_id"`
	Owner   string `json:"owner"`
}

type identity struct {
	Profile, AppID, Identity, TokenStatus string
	Available                             bool
	OnBehalfOf                            struct{ OpenID, UserName string }
}

var ErrChanged = errors.New("飞书应用或账号已变更，已暂停交互。请确认当前登录身份后在本机运行 mazai init")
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
func (u identity) binding() binding { return binding{u.Profile, u.AppID, u.OnBehalfOf.OpenID} }

func Discover(ctx context.Context) (*Client, error) {
	bin, err := exec.LookPath("lark-cli")
	if err != nil {
		return nil, errors.New("未发现可用的 IM 渠道，请安装 lark-cli 并登录飞书")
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

func (c *Client) CheckBinding(dir string) (bool, error) {
	data, err := os.ReadFile(filepath.Join(dir, "feishu-binding.json"))
	if os.IsNotExist(err) {
		return false, nil
	}
	var b binding
	if err != nil || json.Unmarshal(data, &b) != nil || b.Profile == "" || b.AppID == "" || !openID.MatchString(b.Owner) {
		return false, errors.New("飞书绑定记录无法读取，请在本机检查 ~/.mazai/feishu-binding.json")
	}
	if b != c.bound {
		return false, ErrChanged
	}
	return true, nil
}

// No automatic switch on identity changes. Only 'init' may replace a binding.
func (c *Client) Bind(ctx context.Context, dir string, replace bool, confirm func(string) bool) error {
	ok, err := c.CheckBinding(dir)
	if ok {
		return nil
	}
	if err != nil && !(replace && errors.Is(err, ErrChanged)) {
		return err
	}
	label := fmt.Sprintf("飞书账号 %q（%s），应用 %q", c.name, c.bound.Owner, c.bound.AppID)
	if err != nil {
		label = "将替换原绑定。" + label
	}
	if !confirm(label) {
		return errors.New("未确认，保留原有状态")
	}
	if err := c.Verify(ctx); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".binding-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(c.bound)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, "feishu-binding.json"))
}

// Preflight never starts a listener or sends a message. Do not report actual
// directory visibility or remote delivery based on a dry run.
func (c *Client) Doctor(ctx context.Context, dir string) error {
	fmt.Println("飞书用户与机器人属于同一应用")
	if c.refresh {
		fmt.Println("用户令牌待刷新，实际搜索可能需要重新登录")
	}
	ok, err := c.CheckBinding(dir)
	if err != nil {
		return err
	}
	if ok {
		fmt.Println("本机绑定与当前身份一致")
	} else {
		fmt.Println("尚未绑定，首次启动 mazai serve --live 时确认即可")
	}
	checks := []struct {
		label, role string
		args        []string
	}{
		{"查人", "user", []string{"contact", "+search-user", "--as", "user", "--query", "mazai-preflight", "--exclude-external-users"}},
		{"机器人发送", "bot", []string{"im", "+messages-send", "--as", "bot", "--user-id", c.bound.Owner, "--text", "mazai-preflight"}},
		{"单聊订阅", "bot", []string{"event", "consume", eventKey, "--as", "bot"}},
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
		if execErr != nil || json.Unmarshal(out, &r) != nil || !r.OK || !r.Dry || r.Identity != check.role {
			fmt.Println(check.label, "预检失败")
			failed = true
		} else {
			fmt.Println(check.label, "预检通过")
		}
	}
	if failed {
		return errors.New("请检查 lark-cli 授权和版本")
	}
	return c.Verify(ctx)
}
