package cli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"mazai/internal/bridge"
)

func call(parent context.Context, path string, r bridge.Request) (bridge.Result, error) {
	var res bridge.Result
	limit := r.Wait + 35*time.Second
	// Distinct wire operations prevent older services from granting or using
	// unlimited authorization, even if they replace the daemon after a probe.
	switch r.Op {
	case "revoke":
		if r.Ref != "" {
			r.Op = "revoke_ref"
		} else if r.All {
			r.Op = "revoke_all"
		}
	case "authorize":
		r.Op = "authorize_timed"
		if r.Session == "default" {
			r.Op = "authorize_conversation"
		}
		limit = 105 * time.Second // local dialog + subscription
	case "ask":
		r.Op = "ask_timed"
		if r.Grant != "" {
			r.Op = "ask_conversation"
		}
		limit = 35 * time.Second
	}
	if r.File != nil {
		limit = 165 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	if needsProof(r) {
		key, err := readResumeKey(filepath.Dir(path))
		if err != nil {
			if os.IsNotExist(err) {
				if r.Op == "request_status" || r.Grant != "" {
					return res, errOffline
				}
				return res, errors.New("未找到本地接续凭证，请检查服务是否运行或已经重启")
			}
			return res, err
		}
		r.Proof = proof(key, r)
	}
	meta, err := json.Marshal(r)
	if err != nil {
		return res, err
	}
	url, body := "http://local/", meta
	if r.File != nil {
		url += "file"
		body = r.File.Data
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
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&res) != nil {
		return res, errors.New("本地服务响应无效")
	}
	return res, nil
}
