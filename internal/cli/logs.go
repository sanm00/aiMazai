package cli

import (
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"mazai/internal/bridge"
)

const maxLogSize = 1 << 20

type serviceLog struct {
	mu         sync.Mutex
	path, mode string
	file       *os.File
	size       int64
}

func logPath(dir string) (string, error) {
	folder := filepath.Join(dir, "logs")
	if err := os.Mkdir(folder, 0700); err != nil && !os.IsExist(err) {
		return "", err
	}
	st, err := os.Lstat(folder)
	if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		return "", errors.New("~/.mazai/logs 必须为自己的私有目录，权限 0700")
	}
	return filepath.Join(folder, "mazai.log"), nil
}

func openLog(path string, flags int) (*os.File, error) {
	f, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0600)
	if err != nil {
		return nil, err
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm()&0077 != 0 || int(st.Sys().(*syscall.Stat_t).Uid) != os.Getuid() {
		f.Close()
		return nil, errors.New("日志必须是自己的私有普通文件")
	}
	return f, nil
}

func startLog(dir, mode string) (*serviceLog, error) {
	path, err := logPath(dir)
	if err != nil {
		return nil, err
	}
	l := &serviceLog{path: path, mode: mode}
	return l, l.open()
}
func (l *serviceLog) open() error {
	f, err := openLog(l.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY)
	if err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil {
		f.Close()
		return err
	}
	l.file, l.size = f, st.Size()
	return nil
}
func (l *serviceLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file != nil {
		l.file.Close()
		l.file = nil
	}
}

// Never log request structs, message content, users, session names or raw errors.
func (l *serviceLog) event(event, state, id, agent string) {
	if !bridge.AgentName.MatchString(agent) {
		agent = "unknown"
	}
	ref := ""
	if id != "" {
		digest := sha256.Sum256([]byte(id))
		ref = fmt.Sprintf(" ref=%x", digest[:5])
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return
	}
	line := fmt.Sprintf("%s mode=%s agent=%s event=%s state=%s%s\n", time.Now().Format(time.RFC3339), l.mode, agent, event, state, ref)
	if l.size+int64(len(line)) > maxLogSize {
		if os.Rename(l.path, l.path+".1") != nil {
			return
		}
		l.file.Close()
		l.file = nil
		if l.open() != nil {
			return
		}
	}
	n, _ := io.WriteString(l.file, line)
	l.size += int64(n)
}

func showLogs(ctx context.Context, dir string, args []string) error {
	f := flag.NewFlagSet("logs", flag.ContinueOnError)
	n := f.Int("n", 50, "最近多少行，0 到 10000")
	follow := f.Bool("f", false, "持续查看新日志")
	f.BoolVar(follow, "follow", false, "持续查看新日志")
	if err := f.Parse(args); err != nil {
		return err
	}
	if *n < 0 || *n > 10000 || f.NArg() != 0 {
		return errors.New("用法：mazai logs [-n 50] [-f]")
	}
	path, err := logPath(dir)
	if err != nil {
		return err
	}
	if !*follow && *n > 0 {
		if info, err := os.Lstat(path); os.IsNotExist(err) || (err == nil && info.Mode().IsRegular() && info.Size() == 0) {
			fmt.Fprintln(os.Stderr, "暂无服务日志，启动新版服务后开始记录。")
			return nil
		}
	}
	return tailLog(ctx, path, *n, *follow, os.Stdout)
}

func tailLog(ctx context.Context, path string, n int, follow bool, out io.Writer) error {
	var previous os.FileInfo
	var offset int64
	first := true
	for {
		f, err := openLog(path, os.O_RDONLY)
		if err == nil {
			info, err := f.Stat()
			if err != nil {
				f.Close()
				return err
			}
			if previous == nil || !os.SameFile(previous, info) || info.Size() < offset {
				offset = 0
			}
			previous = info
			// Bound reads even if a file was replaced outside Mazai.
			if info.Size()-offset > maxLogSize {
				offset = info.Size() - maxLogSize
			}
			data, err := io.ReadAll(io.NewSectionReader(f, offset, info.Size()-offset))
			f.Close()
			if err != nil {
				return err
			}
			offset += int64(len(data))
			lines := string(data)
			if first {
				list := strings.SplitAfter(lines, "\n")
				lines = strings.Join(list[max(0, len(list)-1-n):], "")
			}
			if _, err := io.WriteString(out, lines); err != nil {
				return err
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		first = false
		if !follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(300 * time.Millisecond):
		}
	}
}
