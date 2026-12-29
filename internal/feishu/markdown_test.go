package feishu

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestMessageContent(t *testing.T) {
	for _, text := range []string{
		"你好，任务完成了 ✅", "line one\nline two\n", "1.2.3", "issue #123", "C# 12",
		"foo_bar_baz", "https://example.org/a_b_c", "2 * 3 * 4", "a > b", "a | b",
		"hello [world]", "a ** b", "file*.txt", "\\*literal\\*", "#tag", "-42",
	} {
		kind, content := messageContent(text)
		body := encodeContent(content)
		var msg map[string]string
		if kind != "text" || json.Unmarshal(body, &msg) != nil || len(msg) != 1 || msg["text"] != text {
			t.Errorf("plain text %q became %s %s", text, kind, body)
		}
	}
	for _, text := range []string{
		"标题\n### 二级", "> 引用", "- item", "+ item", "1. item", "2) item", "- [x] ok",
		"**加粗**", "这是**重点**。", "*斜体*", "_word_", "__strong__", "~~done~~",
		"标题\n---\n", "A | B\n:--- | ---:\na | b", "|A|B|\r\n|---|---|\r\n|a|b|",
		"运行 `go test`", "[docs](https://example.org?a=1&b=2)", "~~~go\nfmt.Println(1)\n~~~",
		"```go\r\nif a < b && b > c { println(\"你好\") }\r\n```\r\n  \n",
		"**ok**" + strings.Repeat("a", (16<<10)-6),
	} {
		kind, content := messageContent(text)
		body := encodeContent(content)
		var msg struct {
			Locale struct {
				Content [][]struct{ Tag, Text string }
			} `json:"zh_cn"`
		}
		if kind != "post" || json.Unmarshal(body, &msg) != nil || len(msg.Locale.Content) != 1 || len(msg.Locale.Content[0]) != 1 {
			t.Errorf("wrong Markdown envelope for %.60q: %s", text, kind)
			continue
		}
		if item := msg.Locale.Content[0][0]; item.Tag != "md" || item.Text != text {
			t.Errorf("Markdown changed for %.60q", text)
		}
	}
}
