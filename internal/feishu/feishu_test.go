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

func TestResolve(t *testing.T) {
	var d directory
	err := json.Unmarshal([]byte(`{"users":[
 {"open_id":"ou_0001","localized_name":"张三","department":"总部-研发","enterprise_email":"a@example.com"},
 {"open_id":"ou_0002","localized_name":"张三","department":"总部-市场"},
 {"open_id":"ou_0003","localized_name":"张三","department":"研发","is_cross_tenant":true},
 {"open_id":"ou_0004","localized_name":"张三丰","department":"研发"}
 ]}`), &d)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := d.resolve(bridge.Target{Name: "张三"}); e.Code != "AMBIGUOUS_RECIPIENT" || len(e.Candidates) != 2 {
		t.Fatal(e)
	}
	for _, tc := range []bridge.Target{{Name: "张三", Department: "研发"}, {Name: "A@example.com"}} {
		if id, e := d.resolve(tc); id != "ou_0001" || e != nil {
			t.Fatal(id, e)
		}
	}
	if _, e := d.resolve(bridge.Target{Name: "张"}); e.Code != "RECIPIENT_NOT_FOUND" {
		t.Fatal(e)
	}
	d.More = true
	if _, e := d.resolve(bridge.Target{Name: "张三", Department: "研发"}); e.Code != "REFINE_RECIPIENT" {
		t.Fatal(e)
	}
}

const valid = `{"type":"im.message.receive_v1","chat_type":"p2p","chat_id":"oc_1","message_type":"text","sender_type":"user","sender_id":"ou_owner","message_id":"om_reply","reply_to":"om_parent","content":"继续"}`

func TestFilter(t *testing.T) {
	for old, repl := range map[string]string{"p2p": "group", "text": "image", "user": "bot", "reply_to": "root_id", "message_id": "id", "im.message.receive_v1": "other"} {
		if _, ok := parseEvent([]byte(strings.Replace(valid, old, repl, 1))); ok {
			t.Fatal(old)
		}
	}
}
func TestCLIContract(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "fake")
	// Only this synthetic executable is called, even on hosts with lark-cli installed.
	err := os.WriteFile(path, []byte(`#!/bin/sh
set -eu
if [ "$1" = whoami ]; then
 echo '{"available":true,"identity":"user","profile":"demo","appId":"cli_demo","onBehalfOf":{"openId":"ou_owner"}}'
 exit 0
fi
test "$1 $2" = "--profile demo"
shift 2
case "$1" in
contact)
 test "$2 $3 $4 $5 $6 $7" = "+search-user --as user --query Chris --exclude-external-users"
 echo '{"ok":true,"data":{"users":[{"open_id":"ou_user","localized_name":"Chris"}]}}'
 ;;
im)
 test "${10}" = "-"
 if [ "$8" = post ]; then
  test "$2 $3 $4 $5 $6 $7 $8 $9" = "+messages-send --as bot --user-id ou_owner --msg-type post --content"
  test "$(cat)" = '{"zh_cn":{"content":[[{"tag":"md","text":"**done**"}]]}}'
  echo '{"ok":true,"data":{"message_id":"om_parent","chat_id":"oc_1"}}'
 else
  test "$2 $3 $4 $5 $6 $7 $8 $9" = "+messages-send --as user --user-id ou_user --msg-type text --content"
  test "$(cat)" = '{"text":"hello"}'
  echo '{"ok":true,"data":{"message_id":"om_text","chat_id":"oc_2"}}'
 fi
 ;;
event)
 test "$2 $3 $4 $5" = "consume im.message.receive_v1 --as bot"
 echo '[event] ready event_key=im.message.receive_v1' >&2
 echo '`+valid+`'
 cat >/dev/null
 ;;
*) exit 1;;
esac
`), 0700)
	if err != nil {
		t.Fatal(err)
	}
	c := Client{bin: path, bound: binding{Profile: "demo", AppID: "cli_demo", Owner: "ou_owner"}}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	receipt, e := c.Send(ctx, bridge.Target{Name: "Chris"}, "hello", "req_test")
	if e != nil || receipt.ID != "om_text" {
		t.Fatal(receipt, e)
	}
	// The incoming event describes the user's text, even for a post parent.
	receipt, e = c.Send(ctx, bridge.Target{Name: "me"}, "**done**", "req_markdown")
	if e != nil || receipt.ID != "om_parent" || receipt.Chat != "oc_1" {
		t.Fatal(receipt, e)
	}
	ready := false
	received := false
	c.Listen(ctx, func() { ready = true }, func(evt bridge.Event) {
		received = ready && evt.Text == "继续" && evt.Parent == receipt.ID && evt.Chat == receipt.Chat
		cancel()
	})
	if !received {
		t.Fatal("listener failed")
	}
}
