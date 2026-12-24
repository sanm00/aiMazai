package feishu

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"mazai/internal/bridge"
)

func failure(code string, detail bridge.Diagnostic) *bridge.Result {
	result := bridge.Error(code)
	result.Diagnostic = &detail
	return result
}

func validateID(value, prefix, field string) string {
	if value == "" {
		return "missing_" + field
	}
	if !strings.HasPrefix(value, prefix) || len(value) == len(prefix) {
		return "invalid_" + field
	}
	return ""
}

// lark-cli writes errors to stderr on nonzero exit. Output captures bounded
// stderr in ExitError. Never pass command arguments, raw output or errors on.
func (c *Client) run(ctx context.Context, stage string, dst any, stdin []byte, args ...string) bridge.Diagnostic {
	cmd := c.cmd(ctx, args...)
	cmd.Stdin = bytes.NewReader(stdin)
	out, err := cmd.Output()
	d := bridge.Diagnostic{Stage: stage}
	if err != nil {
		var exit *exec.ExitError
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			d.Reason = "timeout"
		case ctx.Err() != nil:
			d.Reason = "cancelled"
		case errors.As(err, &exit):
			d.Reason = "cli_exit"
			if !readError(exit.Stderr, &d) {
				readError(out, &d)
			}
		default:
			d.Reason = "cli_exec"
		}
		return d
	}
	return decodeResponse(stage, out, dst)
}

type apiFields struct {
	Code      json.Number `json:"code"`
	Message   string      `json:"message"`
	Msg       string      `json:"msg"`
	LogID     string      `json:"log_id"`
	TraceID   string      `json:"trace_id"`
	RequestID string      `json:"request_id"`
}

type envelope struct {
	apiFields
	OK    *bool           `json:"ok"`
	Dry   bool            `json:"dry_run"`
	Data  json.RawMessage `json:"data"`
	Error *apiFields      `json:"error"`
}

func readError(raw []byte, d *bridge.Diagnostic) bool {
	var e envelope
	if json.Unmarshal(raw, &e) == nil {
		if !e.failed() {
			return false
		}
		e.describe(d)
		return true
	}
	// Warnings can accompany the error on stderr. Only accept a complete
	// failure envelope on its own line, never fragments from arbitrary text.
	for len(raw) > 0 {
		line, rest, _ := bytes.Cut(raw, []byte("\n"))
		raw = rest
		var item envelope
		if json.Unmarshal(line, &item) == nil && item.OK != nil && !*item.OK {
			item.describe(d)
			return true
		}
	}
	return false
}

func (e envelope) failed() bool {
	return e.Error != nil || (e.OK != nil && !*e.OK) || (e.Code != "" && e.Code != "0")
}

func decodeResponse(stage string, raw []byte, dst any) bridge.Diagnostic {
	d := bridge.Diagnostic{Stage: stage}
	var e envelope
	switch {
	case len(bytes.TrimSpace(raw)) == 0:
		d.Reason = "empty_output"
	case json.Unmarshal(raw, &e) != nil:
		d.Reason = "invalid_json"
		if json.Valid(raw) {
			d.Reason = "invalid_envelope"
		}
	case e.failed():
		e.describe(&d)
	case e.Dry:
		d.Reason = "dry_run"
	default:
		if len(e.Data) > 0 {
			raw = e.Data
		}
		if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
			d.Reason = "invalid_data"
		} else if err := json.Unmarshal(raw, dst); err != nil {
			d.Reason = "invalid_data"
			if mismatch, ok := err.(*json.UnmarshalTypeError); ok {
				switch mismatch.Field {
				case "message_id", "chat_id", "file_key", "image_key":
					d.Reason = "invalid_" + mismatch.Field
				}
			}
		}
	}
	if d.TraceID == "" {
		d.TraceID = e.trace()
	}
	return d
}

func (e envelope) describe(d *bridge.Diagnostic) {
	d.Reason = "cli_error"
	fields := e.apiFields
	if e.Error != nil {
		if e.Error.Code != "" {
			fields.Code = e.Error.Code
		}
		if e.Error.Message != "" || e.Error.Msg != "" {
			fields.Message, fields.Msg = e.Error.Message, e.Error.Msg
		}
		d.TraceID = e.Error.trace()
	}
	if d.TraceID == "" {
		d.TraceID = e.trace()
	}
	if code, err := strconv.ParseInt(string(fields.Code), 10, 32); err == nil && code != 0 {
		d.APICode = int(code)
		d.Reason = "api_error"
	}
	if fields.Message == "" {
		fields.Message = fields.Msg
	}
	d.APIMessage = safeDescription(fields.Message)
}

// Only structured trace fields may supply an ID. Reject local request handles,
// Feishu account identifiers, tokens, URLs, whitespace and log delimiters.
var tracePattern = regexp.MustCompile(`(?i)^(?:[0-9][a-z0-9-]{5,63}|[a-f0-9]{6,64}|[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}|(?:trace|log|request)[_-][a-z0-9-]{1,55})$`)

func (f apiFields) trace() string {
	for _, id := range []string{f.LogID, f.TraceID, f.RequestID} {
		if tracePattern.MatchString(id) {
			return id
		}
	}
	return ""
}

// Free text can echo names, files, tokens or an entire message. Keep only
// recognized diagnostic phrases, never arbitrary unknown words or values.
var descriptions = regexp.MustCompile(`(?i)\b(?:` +
	`access denied|permission denied|no permission|insufficient permissions?|missing scopes?|forbidden|unauthorized|` +
	`invalid (?:access token|tenant access token|user access token|parameter|param|argument|request(?: param)?|receive_id|open_id|chat_id|file_key|image_key|message content|msg_type|file type)|` +
	`(?:receive_id|open_id|chat_id|file_key|image_key|user|file|resource) (?:is )?(?:invalid|not found|does not exist)|` +
	`(?:app|bot) (?:is )?(?:not available(?: to the user)?|not in (?:the )?chat|not enabled|has no availability to this user)|` +
	`(?:app|bot) (?:has no permission|is disabled)|(?:file|image|message) (?:is )?too large|invalid (?:receive id|file key|image key|message type)|` +
	`user (?:has blocked the bot|is not in the app availability scope)|` +
	`rate limit(?: exceeded)?|frequency limit(?: exceeded)?|too many requests|request timeout|` +
	`internal (?:server )?error|service unavailable|bad request|failed to send message|unsupported (?:message|file) type` +
	`)\b|权限不足|无权限|没有权限|缺少权限|参数错误|无效参数|用户不存在|机器人不可用|请求过于频繁|请求超时|发送失败|文件不存在|文件过大|服务不可用`)

func safeDescription(message string) string {
	if message == "" {
		return ""
	}
	if len(message) > 4096 {
		message = message[:4096]
	}
	matches := descriptions.FindAllString(message, 3)
	if len(matches) == 0 {
		return "[redacted]"
	}
	return strings.Join(matches, ", ")
}
