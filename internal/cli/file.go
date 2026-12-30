package cli

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"mazai/internal/bridge"
)

var tooLarge = commandError{"FILE_TOO_LARGE", errors.New("内容超过马仔的 30 MB 上限，未发送")}

func (c *command) readFile(path string) error {
	// Open as the caller, never as the daemon. Avoid following the final
	// symlink or blocking on a FIFO. Check the opened descriptor as well.
	invalid := commandError{"INVALID_FILE", errors.New("请选择可读取的非空本地普通文件，不支持目录、符号链接或 URL")}
	st, err := os.Lstat(path)
	if err != nil || !st.Mode().IsRegular() || strings.Contains(path, "://") {
		return invalid
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return invalid
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(st, opened) || opened.Size() == 0 {
		return invalid
	}
	if opened.Size() > bridge.FileLimit {
		return tooLarge
	}
	data := make([]byte, int(opened.Size()))
	if _, err = io.ReadFull(f, data); err != nil {
		return invalid
	}
	if n, err := f.Read(make([]byte, 1)); n != 0 || err != io.EOF {
		return invalid
	}
	c.File = &bridge.File{Name: filepath.Base(path), Data: data}
	if !c.File.Valid() {
		return invalid
	}
	return nil
}

func (c *command) readText(in io.Reader) error {
	limit := int64(bridge.FileLimit)
	if len(c.Mentions) > 0 {
		limit = bridge.TextLimit
	}
	data, err := io.ReadAll(io.LimitReader(in, limit+1))
	if err != nil {
		return errors.New("读取正文失败")
	}
	if len(data) > bridge.FileLimit {
		return tooLarge
	}
	if len(c.Mentions) > 0 && len(data) > bridge.TextLimit {
		return commandError{"INVALID_MENTION", errors.New(messages["INVALID_MENTION"])}
	}
	if len(bytes.TrimSpace(data)) == 0 || !utf8.Valid(data) {
		return errors.New("正文须为非空 UTF-8 文本，发送二进制文件请用 --file")
	}
	c.SetText(data)
	return nil
}

// File bytes travel as a bounded binary body on a separate route.
const fileHeader = "X-Mazai-Request"

func readRequest(w http.ResponseWriter, r *http.Request, req *bridge.Request) bool {
	if r.Method != http.MethodPost {
		return false
	}
	switch r.URL.Path {
	case apiPath, apiPath + "mention":
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 128<<10)).Decode(req) != nil || req.File != nil {
			return false
		}
		if r.URL.Path == apiPath {
			return len(req.Mentions) == 0
		}
		return req.Op == "send" && len(req.Mentions) > 0
	case apiPath + "file":
		meta, err := base64.RawStdEncoding.DecodeString(r.Header.Get(fileHeader))
		if err != nil || len(meta) > 128<<10 || json.Unmarshal(meta, req) != nil ||
			req.Op != "send" || req.Text != "" || req.File == nil || len(req.Mentions) > 0 ||
			r.ContentLength <= 0 || r.ContentLength > bridge.FileLimit {
			return false
		}
		req.File.Data = make([]byte, int(r.ContentLength))
		_, err = io.ReadFull(r.Body, req.File.Data)
		return err == nil
	default:
		return false
	}
}
