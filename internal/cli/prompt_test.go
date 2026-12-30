package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"mazai/internal/bridge"
)

func TestPromptIntent(t *testing.T) {
	for _, in := range []string{"由马仔接管", "请让马仔接管一下这个会话", "马仔，接管", "马仔接管，继续排查", "请评审，完成后用马仔通知我。", "任务完成之后由马仔通知我", "完成后用 Mazai 把结果发给我"} {
		if !wantsPrompt(in) {
			t.Error(in)
		}
	}
	for _, in := range []string{"hello", "为什么马仔接管这么慢", "马仔接管了吗？", "不用马仔接管", "请解释「马仔接管」", "\u0060马仔接管\u0060", "给群里发消息", "用马仔发给我", "<send_user_message_question_reply>马仔接管</send_user_message_question_reply>", "请单向发送，完成后用马仔通知我", "马仔接管，先不要通知我"} {
		if wantsPrompt(in) {
			t.Error(in)
		}
	}
}

func TestNativeRequest(t *testing.T) {
	input := `{"hook_event_name":"UserPromptSubmit","session_id":"session","turn_id":"turn","cwd":"/review","prompt":"马仔接管"}`
	r, ok := nativeRequest("codex", strings.NewReader(input))
	data, _ := json.Marshal(r)
	if !ok || r.Op != "prepare" || r.Session != "session" || r.Early.Digest != bridge.PromptDigest("马仔接管") || strings.Contains(string(data), "马仔接管") {
		t.Fatal(r)
	}
	for _, invalid := range []string{strings.Replace(input, "UserPromptSubmit", "Stop", 1), strings.Replace(input, "/review", "relative", 1), strings.Replace(input, "{", `{"agent_id":"child",`, 1), strings.Replace(input, `"turn"`, `""`, 1), input + input} {
		if _, ok := nativeRequest("codex", strings.NewReader(invalid)); ok {
			t.Error(invalid)
		}
	}
	if _, ok := nativeRequest("deepseek", strings.NewReader(input)); ok {
		t.Fatal("wrong host")
	}
}

func TestPluginLink(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "plugins", "mazai")
	for i := 0; i < 2; i++ {
		if err := linkPluginCLI(dir); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if linkPluginCLI(dir) == nil {
		t.Fatal("overwrote file")
	}
}
