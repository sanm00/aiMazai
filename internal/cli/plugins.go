package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"mazai/internal/agent/codex"
)

// Desktop hosts don't necessarily inherit the login shell's PATH.
func linkPluginCLI(dir string) error {
	root := filepath.Join(dir, "plugins")
	if err := os.Mkdir(root, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("插件目录不可用，请检查 %s 的权限", root)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		return err
	}
	target := filepath.Join(root, "mazai")
	if old, err := os.Readlink(target); err == nil && old == exe {
		return nil
	} else if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("不覆盖已有文件 %s", target)
	}
	tmp, err := os.MkdirTemp(root, ".link-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	path := filepath.Join(tmp, "mazai")
	if err = os.Symlink(exe, path); err != nil {
		return err
	}
	return os.Rename(path, target)
}

// Copy only the shipped files, including the hidden marketplace and manifest.
// Never write through a symlink in a pre-existing installation.
func codexSource(assets fs.FS, root string, install bool) error {
	sub, err := fs.Sub(assets, "plugins/codex")
	if err != nil {
		return err
	}
	return fs.WalkDir(sub, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		path := filepath.Join(root, name)
		st, err := os.Lstat(path)
		if entry.IsDir() {
			if os.IsNotExist(err) && install {
				return os.Mkdir(path, 0700)
			}
			if err != nil || !st.IsDir() {
				return fmt.Errorf("插件目录不可用 %s", path)
			}
			return nil
		}
		data, readErr := fs.ReadFile(sub, name)
		if readErr != nil {
			return readErr
		}
		if err == nil {
			if !st.Mode().IsRegular() {
				return fmt.Errorf("不覆盖非普通文件 %s", path)
			}
			if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
				return nil
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if !install {
			return errors.New("Codex 插件需要更新")
		}
		return writeInstalledFile(path, data)
	})
}

func installCodex(ctx context.Context, assets fs.FS, dir string) (string, error) {
	root := filepath.Join(dir, "plugins", "codex")
	if err := codexSource(assets, root, true); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	bin := filepath.Join(codex.BinDir(), "codex")
	run := func(out any, args ...string) error {
		cmd := exec.CommandContext(ctx, bin, append([]string{"plugin"}, append(args, "--json")...)...)
		cmd.Dir = dir
		cmd.Stderr = os.Stderr
		b, err := cmd.Output()
		if err != nil {
			return fmt.Errorf("Codex 插件安装失败，请检查 Codex CLI 版本和插件策略。%w", err)
		}
		return json.Unmarshal(b, out)
	}
	var market struct{ MarketplaceName, InstalledRoot string }
	if err := run(&market, "marketplace", "add", root); err != nil {
		return "", err
	}
	local, err := filepath.EvalSymlinks(root)
	registered, e := filepath.EvalSymlinks(market.InstalledRoot)
	if err != nil || e != nil || local != registered || market.MarketplaceName != "mazai-local" {
		return "", errors.New("Codex 本地插件市场路径不匹配")
	}
	var plugin struct{ PluginID, Version, InstalledPath string }
	if err := run(&plugin, "add", codex.PluginID); err != nil {
		return "", err
	}
	var manifest struct{ Version string }
	data, err := fs.ReadFile(assets, "plugins/codex/plugins/mazai/.codex-plugin/plugin.json")
	if err != nil || json.Unmarshal(data, &manifest) != nil || plugin.PluginID != codex.PluginID || plugin.Version == "" || plugin.Version != manifest.Version {
		return "", errors.New("Codex 插件安装后校验失败")
	}
	for _, name := range []string{".codex-plugin/plugin.json", "hooks/hooks.json", "assets/icon.svg"} {
		want, err := fs.ReadFile(assets, "plugins/codex/plugins/mazai/"+name)
		data, e := os.ReadFile(filepath.Join(plugin.InstalledPath, name))
		if err != nil || e != nil || !bytes.Equal(data, want) {
			return "", errors.New("Codex 插件缓存与本地版本不符")
		}
	}
	return codex.HookStatus(ctx), nil
}
