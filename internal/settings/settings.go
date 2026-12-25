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
	AuthorizationTTL string             `json:"authorization_ttl"`
	IdleTimeout      string             `json:"idle_timeout"`
	Channels         map[string]Binding `json:"channels"`
	TTL              time.Duration      `json:"-"`
	Idle             time.Duration      `json:"-"`
}

func (c Config) Channel() string {
	if c.Default == "" {
		return "feishu"
	}
	return c.Default
}

func decode(data []byte, dst *Config) error {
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
func Read(dir, file string) (Config, error) {
	c := Config{AuthorizationTTL: "24h", IdleTimeout: "30m", Channels: make(map[string]Binding)}
	canonical := filepath.Join(dir, "config.json")
	custom := file != "" && filepath.Clean(file) != canonical
	optional := file == ""
	if optional {
		file = canonical
	}
	data, err := os.ReadFile(file)
	if err != nil && !(optional && os.IsNotExist(err)) {
		return c, err
	}
	if err == nil {
		if err := decode(data, &c); err != nil {
			return c, err
		}
		if len(c.Channels) > 0 {
			if custom {
				return c, errors.New("--config 只支持偏好设置，绑定必须使用本机 config.json")
			}
			if !privateFile(file) {
				return c, errors.New("含绑定的 config.json 必须是本人的私有普通文件，权限 0600")
			}
		}
	}
	c.TTL, err = time.ParseDuration(c.AuthorizationTTL)
	if err != nil || c.TTL <= 0 {
		return c, errors.New("authorization_ttl 须为正时长，例如 24h")
	}
	c.Idle, err = time.ParseDuration(c.IdleTimeout)
	if err != nil || c.Idle <= 0 {
		return c, errors.New("idle_timeout 须为正时长，例如 30m")
	}
	return c, nil
}

// The CLI serializes mutations. Replace config.json atomically.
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
	return os.Rename(f.Name(), dst)
}
