package cli

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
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
	l.writeEvent(event, state, id, agent, nil)
}

func (l *serviceLog) writeEvent(event, state, id, agent string, detail *bridge.Diagnostic) {
	if !bridge.AgentName.MatchString(agent) {
		agent = "unknown"
	}
	var fields strings.Builder
	if id != "" {
		digest := sha256.Sum256([]byte(id))
		fmt.Fprintf(&fields, " ref=%x", digest[:5])
	}
	if detail != nil {
		fmt.Fprintf(&fields, " stage=%s reason=%s", detail.Stage, detail.Reason)
		if detail.APICode != 0 {
			fmt.Fprintf(&fields, " api_code=%d", detail.APICode)
		}
		if detail.APIMessage != "" {
			fmt.Fprintf(&fields, " api_message=%q", detail.APIMessage)
		}
		if detail.TraceID != "" {
			fmt.Fprintf(&fields, " trace_id=%s", detail.TraceID)
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.file == nil {
		return
	}
	line := fmt.Sprintf("%s mode=%s agent=%s event=%s state=%s%s\n", time.Now().Format(time.RFC3339), l.mode, agent, event, state, fields.String())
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

func (c command) showLogs(ctx context.Context, dir string) error {
	path, err := logPath(dir)
	if err != nil {
		return err
	}
	return c.tailLog(ctx, path, os.Stdout)
}

func (c command) tailLog(ctx context.Context, path string, out io.Writer) error {
	var previous os.FileInfo
	var offset int64
	first := true
	for {
		lines := []string{}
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
			if len(data) > 0 {
				lines = strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
			}
			if c.Agent != "" {
				lines = slices.DeleteFunc(lines, func(line string) bool { return !strings.Contains(line, " agent="+c.Agent+" ") })
			}
			if first {
				lines = lines[max(0, len(lines)-c.lines):]
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		if c.machine && !c.follow {
			return json.NewEncoder(out).Encode(lines)
		}
		for _, line := range lines {
			if c.machine {
				err = json.NewEncoder(out).Encode(line)
			} else {
				_, err = fmt.Fprintln(out, line)
			}
			if err != nil {
				return err
			}
		}
		first = false
		if !c.follow {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(300 * time.Millisecond):
		}
	}
}
