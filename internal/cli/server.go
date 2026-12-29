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
	"sync"
	"syscall"
	"time"

	"mazai/internal/agent/dsh"
	"mazai/internal/bridge"
	"mazai/internal/settings"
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

func serve(parent context.Context, dir string, args []string, background bool) (runErr error) {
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
	mode := "demo"
	if *live {
		mode = "live"
	}
	log, err := startLog(dir, mode)
	if err != nil {
		return err
	}
	defer log.close()
	log.event("service", "starting", "", "service")
	defer func() {
		state := "stopped"
		if runErr != nil {
			state = "failed"
		}
		log.event("service", state, "", "service")
	}()
	var ch bridge.Channel = bridge.Demo{Out: os.Stdout}
	var active account

	ttl := bridge.DefaultAuthorizationTTL
	var idle time.Duration
	owner := "local"
	if *live {
		if !background {
			if err = terminal(); err != nil {
				return err
			}
		}
		cfg, err := settings.Read(dir, *file)
		if err != nil {
			return err
		}
		active, err = discover(parent, cfg.Channel())
		if err != nil {
			return err
		}
		if background {
			// An Agent invocation cannot create or replace the local binding.
			bound, err := active.CheckBinding(dir)
			if err != nil {
				return err
			}
			if !bound {
				return errors.New("请先在本机终端运行 mazai channels init feishu 确认身份")
			}
		} else if err = active.Bind(parent, dir, false, confirm(parent)); err != nil {
			return err
		}
		ch, owner, ttl, idle = active, active.Owner(), cfg.TTL, cfg.Idle
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	fatal := make(chan error, 3)
	prompt := func(ctx context.Context, label, project string) *bridge.Result {
		return confirmConnect(ctx, label, project, ch.Name(), ttl)
	}
	h := newHub(ctx, ch, owner, !*live, prompt, fatal)
	h.AuthorizationTTL = ttl
	h.Log = log.writeEvent
	if *live {
		h.IdleTimeout = idle
		h.Agents = agentAdapters
	}
	defer h.Close()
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
		if *live && r.URL.Path == dsh.VerifyPath {
			deepseek.Verify(w, r)
			return
		}
		var req bridge.Request
		if !readRequest(w, r, &req) {
			http.Error(w, "bad request", 400)
			return
		}
		if req.Op == "stop" {
			json.NewEncoder(w).Encode(bridge.Result{Status: "stopped"})
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			cancel()
			return
		}
		result := h.Do(r.Context(), req)
		switch req.Op {
		case "connect", "disconnect":
			state := result.Status
			if result.Code != "" {
				state = result.Code
			}
			log.event(req.Op, state, result.Ref, req.Agent)
		}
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
	log.event("service", "ready", "", "service")
	var lines <-chan string
	if background {
		fmt.Println("READY")
		os.Stdout.Close()
	} else {
		if *live {
			fmt.Printf("%s 已就绪，在任务中使用 mazai connect，使用 mazai disconnect 断开，输入 quit 退出。\n", ch.Name())
		} else {
			fmt.Println("离线演示已就绪，不连接飞书。只演示 send，输入 quit 退出。")
		}
		lines = consoleLines(ctx)
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-fatal:
			log.event("service", "listener_failed", "", "service")
			return err
		case <-ticker.C:
			if active != nil {
				if err := active.Verify(ctx); err != nil {
					log.event("identity", "IDENTITY_UNVERIFIED", "", "service")
					return err
				}
			}
		case line, ok := <-lines:
			if !ok || line == "quit" {
				return nil
			}
			fmt.Println("输入 quit 退出")
		}
	}
}

func consoleLines(ctx context.Context) <-chan string {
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
	return lines
}

// Send-only clients never need the event subscription. All approved sessions
// share one listener that must be ready before the first connection is established.
func newHub(ctx context.Context, ch bridge.Channel, owner string, demo bool, prompt bridge.Approve, fatal chan<- error) *bridge.Hub {
	type subscription struct {
		ready, failed chan struct{}
	}
	var mu sync.Mutex
	var active *subscription
	h := bridge.New(ch, owner, demo, prompt)
	h.EnsureListening = func(request context.Context) *bridge.Result {
		if request.Err() != nil {
			return bridge.Error("INTERRUPTED")
		}
		mu.Lock()
		if active == nil {
			active = &subscription{make(chan struct{}), make(chan struct{})}
			go func(s *subscription) {
				err := ch.(bridge.Subscriber).Listen(ctx, func() {
					h.Listening.Store(true)
					close(s.ready)
				}, h.Receive)
				h.Listening.Store(false)
				select {
				case <-s.ready:
					// Losing a running subscriber invalidates active connections.
					if ctx.Err() == nil {
						fatal <- err
					}
				default:
					// Keep send usable and allow a
					// future, explicitly approved connection to try subscribing again.
					mu.Lock()
					active = nil
					close(s.failed)
					mu.Unlock()
				}
			}(active)
		}
		sub := active
		mu.Unlock()
		select {
		case <-sub.failed:
			return bridge.Error("SUBSCRIPTION_FAILED")
		case <-sub.ready:
			if !h.Listening.Load() || ctx.Err() != nil {
				return bridge.Error("SUBSCRIPTION_FAILED")
			}
			return nil
		case <-ctx.Done():
			return bridge.Error("SUBSCRIPTION_FAILED")
		case <-request.Done():
			return bridge.Error("INTERRUPTED")
		case <-time.After(32 * time.Second):
			return bridge.Error("SUBSCRIPTION_FAILED")
		}
	}
	return h
}
