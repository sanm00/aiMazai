package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"mazai/internal/bridge"
)

func homeDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(home, ".mazai")
	if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return "", errors.New("~/.mazai 必须为自己的私有目录，权限 0700")
	}
	return dir, nil
}

func serve(parent context.Context, dir string, args []string) error {
	f := flag.NewFlagSet("serve", flag.ContinueOnError)
	live := f.Bool("live", false, "启用真实飞书收发，默认离线演示")
	file := f.String("config", "", "可选配置路径，默认 ~/.mazai/config.json")
	if err := f.Parse(args); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New("serve 参数无效")
	}
	lock, err := lockService(dir)
	if err != nil {
		return err
	}
	defer lock.Close()
	var ch bridge.Channel = bridge.Demo{Out: os.Stdout}
	var active account
	timeout := 24 * time.Hour
	owner := "local"
	if *live {
		if err = terminal(); err != nil {
			return err
		}
		cfg, t, err := readConfig(dir, *file)
		if err != nil {
			return err
		}
		active, err = discover(parent, cfg)
		if err != nil {
			return err
		}
		if err = active.Bind(parent, dir, false, confirm(parent)); err != nil {
			return err
		}
		ch, owner, timeout = active, active.Owner(), t
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	h := bridge.New(ch, owner, !*live)
	ready := make(chan struct{})
	fatal := make(chan error, 2)
	if sub, ok := ch.(bridge.Subscriber); ok {
		go func() { fatal <- sub.Listen(ctx, func() { close(ready) }, h.Receive) }()
	} else {
		close(ready)
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-fatal:
		return err
	case <-ready:
	}
	path := filepath.Join(dir, "bridge.sock")
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSocket != 0 {
		if err = os.Remove(path); err != nil {
			return err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return err
	}
	defer l.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return err
	}
	srv := http.Server{ReadTimeout: 10 * time.Second, IdleTimeout: 10 * time.Second, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req bridge.Request
		if r.Method != "POST" || r.URL.Path != "/" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(&req) != nil {
			http.Error(w, "bad request", 400)
			return
		}
		if req.Op == "ask" && req.Timeout == 0 {
			req.Timeout = timeout
		}
		result := h.Do(r.Context(), req)
		json.NewEncoder(w).Encode(result)
		if result.Code == "IDENTITY_UNVERIFIED" {
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case fatal <- errors.New("身份变更或无法校验，服务已暂停。请运行 mazai doctor"):
			default:
			}
		}
	})}
	defer srv.Close()
	go func() { fatal <- srv.Serve(l) }()
	if *live {
		fmt.Printf("%s 已就绪，尚未授权任何会话。本机输入 allow 会话名 或 revoke 会话名，quit 退出。\n", ch.Name())
	} else {
		fmt.Println("离线演示已就绪，不连接飞书。输入 reply req_... 回复内容 模拟回复，quit 退出。")
	}
	lines := make(chan string)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(os.Stdin)
		for sc.Scan() {
			select {
			case lines <- sc.Text():
			case <-ctx.Done():
				return
			}
		}
	}()
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-fatal:
			return err
		case now := <-ticker.C:
			h.Prune(now)
			if active != nil {
				if err := active.Verify(ctx); err != nil {
					return err
				}
			}
		case line, ok := <-lines:
			if !ok || line == "quit" {
				return nil
			}
			parts := strings.SplitN(strings.TrimSpace(line), " ", 3)
			switch {
			case !*live && len(parts) == 3 && parts[0] == "reply":
				h.Receive(bridge.Event{ID: bridge.NewID(), Chat: "local", Parent: parts[1], Sender: owner, Text: parts[2]})
			case *live && len(parts) == 2 && parts[1] != "default" && bridge.SessionName.MatchString(parts[1]) && (parts[0] == "allow" || parts[0] == "revoke"):
				h.Authorize(parts[1], parts[0] == "allow")
				fmt.Println(parts[0], parts[1])
			default:
				fmt.Println("命令无效")
			}
		}
	}
}
