// Package settings stores only non-secret account identifiers and local preferences.
package settings

import (
	"bytes"
	"encoding/json"
	"errors"

	"os"
	"path/filepath"
	"syscall"
	"time"
)

type Binding struct {
	Profile string `json:"profile,omitempty"`
	AppID   string `json:"app_id,omitempty"`
	Owner   string `json:"owner"`
}

type Config struct {
	Default          string             `json:"default_channel"`
	Timeout          string             `json:"timeout"`
	AuthorizationTTL string             `json:"authorization_ttl"`
	Channels         map[string]Binding `json:"channels"`
	TTL              time.Duration      `json:"-"`
	legacy           bool
}

func (c Config) Channel() string {
	if c.Default == "" {
		return "feishu"
	}
	return c.Default
}

func decode(data []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil || d.Decode(dst) != nil || fields == nil {
		return errors.New("配置格式或字段无效，请参考 examples/config.example.json")
	}
	for _, v := range fields {
		if string(v) == "null" {
			return errors.New("配置字段不能为 null")
		}
	}
	return nil
}

func privateFile(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0077 == 0 && int(st.Sys().(*syscall.Stat_t).Uid) == os.Getuid()
}

// A custom --config is a preferences override, never a source of account identity.
func Read(dir, file string) (Config, time.Duration, error) {
	c := Config{Timeout: "24h", AuthorizationTTL: "24h"}
	canonical := filepath.Join(dir, "config.json")
	custom := file != "" && filepath.Clean(file) != canonical
	optional := file == ""
	if optional {
		file = canonical
	}
	data, err := os.ReadFile(file)
	if err != nil && !(optional && os.IsNotExist(err)) {
		return c, 0, err
	}
	if err == nil {
		if err := decode(data, &c); err != nil {
			return c, 0, err
		}
		if len(c.Channels) > 0 {
			if custom {
				return c, 0, errors.New("--config 只支持偏好设置，绑定必须使用本机 config.json")
			}
			if !privateFile(file) {
				return c, 0, errors.New("含绑定的 config.json 必须是本人的私有普通文件，权限 0600")
			}
		}
	}
	t, err := time.ParseDuration(c.Timeout)
	if err != nil || t <= 0 || t > 24*time.Hour {
		return c, 0, errors.New("timeout 须大于 0 且不超过 24h")
	}
	c.TTL, err = time.ParseDuration(c.AuthorizationTTL)
	if err != nil || c.TTL <= 0 {
		return c, 0, errors.New("authorization_ttl 须为正时长，例如 24h")
	}
	if c.Channels == nil {
		c.Channels = make(map[string]Binding)
		if !custom {
			// An explicit channels object, including {}, always supersedes legacy data.
			legacy := filepath.Join(dir, "feishu-binding.json")
			old, err := os.ReadFile(legacy)
			if err == nil {
				var b Binding
				if !privateFile(legacy) || decode(old, &b) != nil {
					return c, 0, errors.New("旧飞书绑定记录无法读取")
				}
				c.Channels["feishu"] = b
				c.legacy = true
			} else if !os.IsNotExist(err) {
				return c, 0, err
			}
		}
	}
	return c, t, nil
}

// Mutations are serialized by the CLI. Never archive the old binding until
// the complete replacement, including user-defined timeouts, is in place.
func (c Config) Save(dir string) error {
	dst := filepath.Join(dir, "config.json")
	if st, err := os.Lstat(dst); err == nil && !st.Mode().IsRegular() {
		return errors.New("config.json 必须为普通文件")
	}
	if c.Default == "" && len(c.Channels) > 0 {
		c.Default = c.Channel()
	}
	f, err := os.CreateTemp(dir, ".config-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	err = enc.Encode(c)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), dst); err != nil {
		return err
	}
	if c.legacy {
		old := filepath.Join(dir, "feishu-binding.json")
		if _, e := os.Lstat(old + ".bak"); !os.IsNotExist(e) {
			return errors.New("配置已保存，旧绑定备份已存在，保留原文件")
		}
		if err = os.Rename(old, old+".bak"); err != nil {
			return errors.New("配置已保存，旧绑定文件未能归档")
		}
	}
	return nil
}
