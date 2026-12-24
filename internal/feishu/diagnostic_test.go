package feishu

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"mazai/internal/bridge"
)

func TestErrorEnvelope(t *testing.T) {
	cases := []struct {
		raw  string
		want bridge.Diagnostic
	}{
		{`{"ok":false,"error":{"type":"api","code":230001,"message":"Invalid parameter: ou_private (test@example.org)\n agent=other","log_id":"20260520-0a1b2c3d","hint":"secret"}}`,
			bridge.Diagnostic{Reason: "api_error", APICode: 230001, APIMessage: "Invalid parameter", TraceID: "20260520-0a1b2c3d"}},
		{`{"code":"99991679","msg":"missing scope for app cli_private","error":{"log_id":"202612240001ABCDEF"}}`,
			bridge.Diagnostic{Reason: "api_error", APICode: 99991679, APIMessage: "missing scope", TraceID: "202612240001ABCDEF"}},
		{`{"ok":false,"trace_id":"trace-abc123","error":{"message":"权限不足，张三 /tmp/report.pdf","log_id":"om_secret"}}`,
			bridge.Diagnostic{Reason: "cli_error", APIMessage: "权限不足", TraceID: "trace-abc123"}},
		{`{"code":123,"msg":"Bearer abc123 user@corp.cn /tmp/a.txt 中文正文","request_id":"log-test123"}`,
			bridge.Diagnostic{Reason: "api_error", APICode: 123, APIMessage: "[redacted]", TraceID: "log-test123"}},
		{`{"ok":false,"error":{"message":"secret","log_id":"trace-123\n state=sent","request_id":"req_abc123","trace_id":"t-privatetoken"}}`,
			bridge.Diagnostic{Reason: "cli_error", APIMessage: "[redacted]"}},
	}
	for _, tc := range cases {
		var d bridge.Diagnostic
		if !readError([]byte(tc.raw), &d) || d != tc.want {
			t.Errorf("got %+v want %+v", d, tc.want)
		}
		if got := decodeResponse("", []byte(tc.raw), &struct{}{}); got != tc.want {
			t.Errorf("stdout got %+v want %+v", got, tc.want)
		}
		b, err := json.Marshal(failure("SEND_UNCONFIRMED", d))
		if err != nil || string(b) != `{"status":"error","code":"SEND_UNCONFIRMED"}` {
			t.Fatal("diagnostics escaped through result", string(b), err)
		}
	}
	if got := safeDescription(strings.Repeat("permission denied secret ", 1000)); got != "permission denied, permission denied, permission denied" {
		t.Fatal(got)
	}
}

func TestErrorAlongsideWarnings(t *testing.T) {
	var d bridge.Diagnostic
	raw := []byte("warning: private\n" + `{"ok":false,"error":{"code":230013,"message":"Bot has NO availability to this user. user@example.org"}}` + "\nprivate")
	if !readError(raw, &d) || d.APICode != 230013 || d.APIMessage != "Bot has NO availability to this user" {
		t.Fatal(d)
	}
	if readError([]byte("warning: private\ninvalid parameter Bearer secret"), &d) {
		t.Fatal("accepted plain text")
	}
}

func TestReceiptDiagnostics(t *testing.T) {
	path := filepath.Join(t.TempDir(), "fake")
	if err := os.WriteFile(path, []byte(`#!/bin/sh
cat >/dev/null
printf '%s' "$RESPONSE"
exit "$EXIT_CODE"
`), 0700); err != nil {
		t.Fatal(err)
	}
	c := Client{bin: path}
	for _, tc := range []struct{ raw, exit, reason string }{
		{"", "0", "empty_output"},
		{"secret", "0", "invalid_json"},
		{`[]`, "0", "invalid_envelope"},
		{`{"ok":true,"data":null}`, "0", "invalid_data"},
		{`{"data":{"message_id":7}}`, "0", "invalid_message_id"},
		{`{"data":{"message_id":"om_ok","chat_id":[]}}`, "0", "invalid_chat_id"},
		{`{"dry_run":true}`, "0", "dry_run"},
		{`{"data":{"chat_id":"oc_1"}}`, "0", "missing_message_id"},
		{`{"message_id":"private"}`, "0", "invalid_message_id"},
		{`{"message_id":"om_1"}`, "0", "missing_chat_id"},
		{`{"message_id":"om_1","chat_id":"oc_"}`, "0", "invalid_chat_id"},
		{`{"ok":false,"error":{"code":123}}`, "2", "api_error"},
		{"private stderr", "1", "cli_exit"},
	} {
		t.Setenv("RESPONSE", tc.raw)
		t.Setenv("EXIT_CODE", tc.exit)
		_, e := c.sendContent(context.Background(), "ou_private", "text", map[string]string{"text": "private"}, "req_private")
		if e == nil || e.Code != "SEND_UNCONFIRMED" || e.Diagnostic == nil || e.Diagnostic.Reason != tc.reason || e.Diagnostic.Stage != "send_text" {
			t.Fatalf("expected %s, got %+v", tc.reason, e)
		}
	}
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	if got := c.run(ctx, "search", &directory{}, nil); got.Reason != "timeout" {
		t.Fatal(got)
	}
}
