package cli

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"mazai/internal/agent/codex"
	"mazai/internal/bridge"
)

func desktopInstalled() bool {
	const app = "Applications/DeepSeek Harness.app/Contents/Resources/runtime/cli/bin/dsh"
	home, _ := os.UserHomeDir()
	for _, root := range []string{"/", home} {
		if _, err := exec.LookPath(filepath.Join(root, app)); err == nil {
			return true
		}
	}
	return false
}

// Run has already created and checked the private data directory.
// The core binary has no external runtime dependencies.
func (c command) initCore() error {
	if c.machine {
		return writeJSON(map[string]string{"status": "ready"})
	}
	fmt.Println("马仔核心环境已就绪。")
	fmt.Println("运行 mazai channels 查看支持的渠道，运行 mazai agents 查看支持的宿主。")
	return nil
}

func desktopProfile(home string) string {
	root := os.Getenv("DSH_HOME")
	if root == "" {
		root = filepath.Join(home, ".dsh")
	}
	return filepath.Join(root, "profiles", "desktop")
}

func (c command) installHosts(ctx context.Context, dir string) error {
	home := filepath.Dir(dir)
	if err := linkPluginCLI(dir); err != nil {
		return err
	}
	dsh := "skipped"
	if c.hosts["deepseek"] {
		if !desktopInstalled() {
			return errors.New("未检测到 DeepSeek Harness Desktop")
		}
		profile := desktopProfile(home)
		if _, err := os.Stat(filepath.Join(profile, "package.json")); err != nil {
			return errors.New("请先打开一次 DeepSeek Harness Desktop，完全退出后重跑 mazai agents init dsh")
		}
		lock, err := lockService(dir)
		if err == nil {
			defer lock.Close()
		} else if !errors.Is(err, errRunning) {
			return err
		}
		dsh, err = installPlugin(ctx, c.assets, dir, profile, lock == nil)
		if err != nil {
			return err
		}
	}
	codexStatus := "skipped"
	if c.hosts["codex"] {
		if codex.BinDir() == "" {
			codexStatus = "cli_not_found"
			fmt.Fprintln(os.Stderr, "未在 PATH 中找到 Codex CLI。共享 Skill 可以安装。请安装并登录 Codex 后重跑 mazai agents init codex。")
		} else {
			var err error
			codexStatus, err = installCodex(ctx, c.assets, dir)
			if err != nil {
				return err
			}
			if codexStatus != "ready" {
				fmt.Fprintln(os.Stderr, "Codex 插件已安装，提前授权尚未确认可用。请在 Codex 的 /hooks 或设置 → Hooks 中检查并信任马仔的 UserPromptSubmit。")
			}
		}
	}
	backup, err := installSkill(c.assets, home, dir)
	if err != nil {
		return err
	}
	if backup != "" {
		fmt.Fprintln(os.Stderr, "已备份原 Skill 文件", backup)
	}
	if c.machine {
		return writeJSON(map[string]any{"status": "installed", "components": map[string]string{"skill": "ready", "dsh": dsh, "codex": codexStatus}})
	}
	fmt.Println("马仔共享 Skill 已就绪。")
	if codexStatus == "ready" {
		fmt.Println("Codex 插件已就绪。")
	}
	if dsh == "installed" {
		fmt.Println("已安装 DSH 插件，请重新打开 DeepSeek Harness。")
	} else if dsh == "ready" {
		fmt.Println("DSH 插件已安装。")
	}
	return nil
}

// Verify the declared source, the actual Desktop link and every bundled file.
func pluginIntact(assets fs.FS, profile, root string) bool {
	manifest, _ := os.ReadFile(filepath.Join(profile, "package.json"))
	var cfg struct {
		Dependencies map[string]string
		DSH          struct{ Profile struct{ Bundles []string } }
	}
	if json.Unmarshal(manifest, &cfg) != nil || !slices.Contains(cfg.DSH.Profile.Bundles, "mazai") {
		return false
	}
	name, ok := strings.CutPrefix(cfg.Dependencies["mazai"], "link:")
	if !ok || name == "" {
		return false
	}
	if !filepath.IsAbs(name) {
		name = filepath.Join(profile, name)
	}
	if st, err := os.Lstat(root); err != nil || !st.IsDir() {
		return false
	}
	local, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	for _, path := range []string{name, filepath.Join(profile, "node_modules", "mazai")} {
		if resolved, err := filepath.EvalSymlinks(path); err != nil || resolved != local {
			return false
		}
	}
	files, err := fs.Glob(assets, "plugins/dsh/mazai-*.tgz")
	if err != nil || len(files) > 1 {
		return false
	}
	installed := os.DirFS(local)
	matches := func(file string, want []byte) bool {
		st, err := os.Lstat(filepath.Join(local, file))
		if err != nil || !st.Mode().IsRegular() || st.Size() != int64(len(want)) {
			return false
		}
		data, err := fs.ReadFile(installed, file)
		return err == nil && bytes.Equal(data, want)
	}
	if len(files) == 0 {
		// Source builds embed the unpacked plugin.
		for _, file := range []string{"package.json", "icon.svg", "index.js", "session.js", "cordis.patch.yml", "locale/en.json", "locale/zh.json", "docs/DETAIL.md", "docs/DETAIL.zh.md"} {
			want, err := fs.ReadFile(assets, "plugins/dsh/"+file)
			if err != nil || !matches(file, want) {
				return false
			}
		}
		return true
	}
	want, err := fs.ReadFile(assets, files[0])
	if err != nil {
		return false
	}
	gz, err := gzip.NewReader(bytes.NewReader(want))
	if err != nil {
		return false
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
		data, err := io.ReadAll(tr)
		if err != nil || !matches(strings.TrimPrefix(header.Name, "package/"), data) {
			return false
		}
	}
}

func installPlugin(ctx context.Context, assets fs.FS, dir, profile string, running bool) (string, error) {
	root := filepath.Join(dir, "plugins", "dsh")
	if pluginIntact(assets, profile, root) {
		return "ready", nil
	}
	if running {
		result, err := call(ctx, filepath.Join(dir, "bridge.sock"), bridge.Request{Op: "sessions"})
		if err != nil || result.Status != "running" {
			return "", errRunning
		}
		for _, session := range result.Sessions {
			if session.Agent == "deepseek" && session.State != "authorized" {
				return "", errors.New("DSH 正在转发任务，结束该连接后请重新运行 mazai agents init dsh")
			}
		}
	}
	tmp, err := os.MkdirTemp(dir, ".init-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err = os.CopyFS(tmp, assets); err != nil {
		return "", err
	}
	cmd := exec.CommandContext(ctx, "/bin/sh", filepath.Join(tmp, "scripts", "install-dsh.sh"))
	cmd.Dir = tmp
	cmd.Stderr = os.Stderr
	if err = cmd.Run(); err != nil {
		return "", fmt.Errorf("DSH 插件安装失败，请检查桌面端版本和依赖后重试。%w", err)
	}
	if !pluginIntact(assets, profile, root) {
		return "", errors.New("DSH 插件安装后文件校验失败")
	}
	return "installed", nil
}

var skillFiles = []string{"SKILL.md", "agents/openai.yaml", "assets/icon.svg"}

func installSkill(assets fs.FS, home, dir string) (string, error) {
	base := filepath.Join(home, ".agents", "skills", "mazai")
	for _, path := range []string{filepath.Join(home, ".agents"), filepath.Dir(base), base, filepath.Join(base, "agents"), filepath.Join(base, "assets")} {
		if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
			return "", err
		}
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			return "", fmt.Errorf("Skill 目录不可用或为符号链接 %s", path)
		}
	}
	var backup string
	type change struct {
		path string
		data []byte
	}
	var pending []change
	for _, name := range skillFiles {
		data, err := fs.ReadFile(assets, "skills/mazai/"+name)
		if err != nil {
			return "", err
		}
		target := filepath.Join(base, name)
		info, err := os.Lstat(target)
		if err == nil {
			if !info.Mode().IsRegular() {
				return "", fmt.Errorf("不覆盖非普通文件 %s", target)
			}
			old, e := os.ReadFile(target)
			if e != nil {
				return "", e
			}
			if bytes.Equal(data, old) {
				continue
			}
			if backup == "" {
				backup, e = os.MkdirTemp(dir, "skill-backup-")
				if e != nil {
					return "", e
				}
			}
			if e = os.WriteFile(filepath.Join(backup, filepath.Base(name)), old, 0600); e != nil {
				return "", e
			}
		} else if !os.IsNotExist(err) {
			return "", err
		}
		pending = append(pending, change{target, data})
	}
	for _, item := range pending {
		if err := writeInstalledFile(item.path, item.data); err != nil {
			return "", err
		}
	}
	return backup, nil
}

func writeInstalledFile(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".mazai-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(tmp.Name(), path)
}
