package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mazai/internal/bridge"
	"mazai/internal/settings"
)

var errOffline = errors.New("马仔服务未运行")
var errLegacy = errors.New("旧版服务不支持此操作，请确认没有待处理的等待后运行 mazai stop，再用新版客户端启动")

// Probe without sending any user content. Only a missing or stale socket
// permits startup. A broken connection after POST never causes a replay.
func probe(ctx context.Context, path string, r bridge.Request) error {
	check, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	res, err := call(check, path, bridge.Request{Op: "status", Session: r.Session, Agent: r.Agent})
	if err != nil {
		return err
	}
	if res.Status != "running" {
		return errLegacy
	}
	if r.File != nil && res.MaxFileBytes == 0 {
		return commandError{"FILE_UNSUPPORTED", errors.New("当前渠道或运行中的旧服务不支持文件发送")}
	}
	if (r.Op == "ask" || r.Op == "authorize") && (!res.RequestScoped || res.AuthorizationTTL == "") {
		return errLegacy
	}
	return nil
}

func ensureService(ctx context.Context, dir string, r bridge.Request) error {
	path := filepath.Join(dir, "bridge.sock")
	err := probe(ctx, path, r)
	if !errors.Is(err, errOffline) {
		return err
	}
	if r.Via == "demo" {
		return errors.New("离线演示未运行，请启动 mazai demo")
	}
	if r.Via != "" {
		cfg, _, err := settings.Read(dir, "")
		if err != nil {
			return err
		}
		if r.Via != cfg.Channel() {
			return commandError{"CHANNEL_UNAVAILABLE", errors.New("指定渠道不可用")}
		}
	}

	// Serialize cold starts, including the check for an existing daemon. The
	// service itself holds serve.lock for its whole lifetime.
	lock, err := os.OpenFile(filepath.Join(dir, "start.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	for {
		err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			break
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
		}
	}
	if err = probe(ctx, path, r); !errors.Is(err, errOffline) {
		return err
	}
	return startBackground(ctx, dir)
}

func startBackground(ctx context.Context, dir string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(exe, "_service")
	cmd.Dir = dir
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// Avoid retaining arbitrary agent variables, API tokens and inherited CLI
	// flags. Authentication continues to use the user's existing lark-cli store.
	for _, name := range []string{"HOME", "PATH", "USER", "LOGNAME", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "__CF_USER_TEXT_ENCODING"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	reader, writer, err := os.Pipe()
	if err != nil {
		return err
	}
	defer reader.Close()
	cmd.Stdout = writer
	err = cmd.Start()
	writer.Close()
	if err != nil {
		return err
	}
	ready := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(reader).ReadString('\n')
		ready <- strings.TrimSpace(line)
	}()
	select {
	case line := <-ready:
		if line == "READY" {
			return cmd.Process.Release()
		}
		_ = cmd.Wait()
		if line == "" {
			return errors.New("后台启动失败，请运行 mazai doctor")
		}
		return fmt.Errorf("后台启动失败，%s", line)
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return ctx.Err()
	}
}
