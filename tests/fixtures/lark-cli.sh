#!/bin/sh
set -eu
if [ "$1" = "whoami" ]; then
 owner=ou_owner
 if [ -e "$HOME/switched" ]; then owner=ou_other; fi
 printf '{"identity":"%s","available":true,"profile":"fake","appId":"cli_demo","onBehalfOf":{"openId":"%s","userName":"Test"}}' "$3" "$owner"
 exit 0
fi
test "$1 $2" = "--profile fake"
shift 2
case "$*" in
 *--dry-run)
 role=bot
 if [ "$1" = "contact" ]; then role=user; fi
 printf '{"ok":true,"dry_run":true,"identity":"%s"}' "$role"
 exit 0;;
esac
case "$1" in
event)
 echo started >> "$HOME/listener"
 echo '[event] ready event_key=im.message.receive_v1' >&2
 while [ ! -f "$HOME/asked" ]; do sleep .05; done
 echo '{"type":"im.message.receive_v1","chat_type":"p2p","chat_id":"oc_chat","message_type":"text","sender_type":"user","sender_id":"ou_owner","message_id":"om_reply","reply_to":"om_ask","content":"received"}'
 cat >/dev/null;;
contact)
 echo '{"ok":true,"data":{"users":[{"open_id":"ou_sam1","localized_name":"Sam","department":"test"},{"open_id":"ou_sam2","localized_name":"Sam","department":"sales"}]}}';;
im)
 echo sent >> "$HOME/sends"
 cat >/dev/null
 if [ "$6" = "ou_owner" ]; then
  touch "$HOME/asked"
  sleep .15
  echo '{"data":{"chat_id":"oc_chat","message_id":"om_ask"},"ok":true}'
 else
  test "$6" = "ou_sam2"
  echo '{"chat_id":"oc_sales","message_id":"om_send"}'
 fi;;
*) exit 1;;
esac
