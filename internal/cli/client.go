package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"strconv"
	"syscall"
	"time"

	"mazai/internal/bridge"
)

// One wire format for commands and files. No fallback to another route.
var apiPath = "/v" + strconv.Itoa(bridge.Protocol) + "/"

func call(parent context.Context, path string, r bridge.Request) (bridge.Result, error) {
	var res bridge.Result
	limit := 35 * time.Second
	if r.File != nil {
		limit = 165 * time.Second
	}
	if r.MayConnect() {
		limit += 150 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	meta, err := json.Marshal(r)
	if err != nil {
		return res, err
	}
	url, body := "http://local"+apiPath, meta
	if r.File != nil {
		url += "file"
		body = r.File.Data
	} else if len(r.Mentions) > 0 {
		// Older services ignore unknown JSON fields. Never let them send
		// the body without its mentions.
		url += "mention"
	}
	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(body))
	if err != nil {
		return res, err
	}
	if r.File != nil {
		req.Header.Set("Content-Type", "application/octet-stream")
		req.Header.Set(fileHeader, base64.RawStdEncoding.EncodeToString(meta))
	}
	transport := &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", path)
	}}
	resp, err := transport.RoundTrip(req)
	if err != nil {
		if errors.Is(err, syscall.ENOENT) || errors.Is(err, syscall.ECONNREFUSED) {
			return res, errOffline
		}
		if errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			return res, errors.New("无法访问本机 Mazai 套接字，请检查宿主沙箱权限")
		}
		return res, errors.New("本地服务不可用或请求中断，请先核实发送结果，勿直接重发")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return res, errors.New("本地服务拒绝请求，请确认 CLI 和服务版本一致")
	}
	if json.NewDecoder(resp.Body).Decode(&res) != nil {
		return res, errors.New("本地服务响应无效")
	}
	if res.Status == "running" && (res.Stats == nil || res.Protocol != bridge.Protocol) {
		return res, errors.New("CLI 与服务协议不一致，请使用同一版本")
	}
	return res, nil
}
