package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"time"

	"mazai/internal/bridge"
)

func call(parent context.Context, path string, r bridge.Request) (bridge.Result, error) {
	var res bridge.Result
	ctx, cancel := context.WithTimeout(parent, r.Wait+35*time.Second)
	defer cancel()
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
		return res, errors.New("本地服务不可用或请求中断，请检查 mazai serve；发送结果不明时请先核实，勿直接重发")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&res) != nil {
		return res, errors.New("本地服务响应无效")
	}
	return res, nil
}
