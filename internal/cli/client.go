package cli

import (
	"bytes"
	"context"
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
	switch r.Op {
	case "authorize":
		limit = 105 * time.Second // local dialog + subscription
	case "ask":
		// A v0.1.0 service prompts on "ask". Use a distinct wire operation
		// even if the daemon changes between the status probe and delivery.
		r.Op = "ask_prepared"
		limit = 35 * time.Second
	}
	ctx, cancel := context.WithTimeout(parent, limit)
	defer cancel()
	if needsProof(r) {
		key, err := readResumeKey(filepath.Dir(path))
		if err != nil {
			if os.IsNotExist(err) {
				return res, errors.New("未找到本地接续凭证，请检查服务是否运行或已经重启")
			}
			return res, err
		}
		r.Proof = proof(key, r)
	}
	b, _ := json.Marshal(r)
	req, err := http.NewRequestWithContext(ctx, "POST", "http://local/", bytes.NewReader(b))
	if err != nil {
		return res, err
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
