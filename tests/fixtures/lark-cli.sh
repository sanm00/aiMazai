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
 case "$1" in
  contact) test "$4" = user; role=user;;
  im) test "$3" = --as; role="$4";;
  event) test "$5" = bot; role=bot;;
  *) exit 1;;
 esac
 printf '{"ok":true,"dry_run":true,"identity":"%s"}' "$role"
 exit 0;;
esac
case "$1" in
event)
 test "$2 $4 $5" = 'consume --as bot'
 echo "[event] ready event_key=$3" >&2
 test "$3" = im.message.receive_v1
 echo started >> "$HOME/listener"
 cat >/dev/null;;
contact)
 if [ -e "$HOME/fail-search" ]; then
  echo '{"ok":false,"error":{"code":99991679,"message":"missing scope for cli_secret","log_id":"20260520-0a1b2c3d"}}' >&2
  exit 1
 fi
 echo '{"ok":true,"data":{"users":[{"open_id":"ou_sam1","localized_name":"Sam","department":"test"},{"open_id":"ou_sam2","localized_name":"Sam","department":"sales","enterprise_email":"sam@example.com"},{"open_id":"ou_owner","localized_name":"Test","enterprise_email":"owner@example.com"}]}}';;
im)
 case "$2" in
  +chat-members-list)
   test "$*" = 'im +chat-members-list --as user --chat-id oc_team --member-types user --member-id-type open_id --page-all --page-limit 0 --format json'
   echo queried >> "$HOME/member-lookups"
   if [ -e "$HOME/fail-members" ]; then exit 1; fi
   echo '{"ok":true,"data":{"chat_id":"oc_team","users":[{"name":"Sam","member_id":"ou_sam1"},{"name":"张三","member_id":"ou_zhang"},{"name":"Sam","member_id":"ou_sam2"},{"name":"Li Si","member_id":"ou_lisi"}],"user_total":4,"has_more":false}}'
   exit 0;;
  +chat-search)
   test "$3 $4 $5 $6" = '--as user --query Team'
   test "$7 $8 $9" = '--disable-search-by-user --search-types private,public_joined'
   echo '{"ok":true,"data":{"chats":[{"name":"Team","chat_id":"oc_team"}]}}'
   exit 0;;
  chats)
   test "$3 $4 $5 $6" = 'get --as user --chat-id'
   case "$7" in
    oc_team) echo '{"ok":true,"data":{"name":"Team","chat_mode":"group","chat_status":"normal","external":false}}';;
    oc_external) echo '{"ok":true,"data":{"chat_mode":"group","chat_status":"normal","external":true}}';;
    oc_dm) echo '{"ok":true,"data":{"chat_mode":"p2p","chat_status":"normal","external":false}}';;
    *) exit 1;;
   esac
   exit 0;;
 esac
 if [ "$2" = "images" ]; then
  test "$3 $4 $6" = "create --as --data"
  test "$7" = '{"image_type":"message"}'
  test "$8 $9" = "--file image=-"
  echo "$5" > "$HOME/upload-role"
  cat > "$HOME/upload"
  if [ -e "$HOME/bad-image-key" ]; then
   echo '{"ok":true,"data":{"image_key":"file_wrong"}}'
  else
   echo '{"ok":true,"data":{"image_key":"img_fixture"}}'
  fi
  exit 0
 fi
 if [ "$2" = "files" ]; then
  test "$3 $4 $6" = "create --as --data"
  echo "$5" > "$HOME/upload-role"
  test "$8 $9" = "--file file=-"
  printf '%s' "$7" > "$HOME/upload-meta"
  cat > "$HOME/upload"
  if [ -e "$HOME/fail-upload" ]; then exit 1; fi
  if [ -e "$HOME/drift" ]; then touch "$HOME/switched"; fi
  echo '{"ok":true,"data":{"file_key":"file_fixture"}}'
  exit 0
 fi
 if [ "$5" = --chat-id ]; then
  test "$2 $3 $4 $6" = '+messages-send --as user oc_team'
  test "$9 ${10}" = '--content -'
  if [ "$8" = file ] || [ "$8" = image ]; then test "$(cat "$HOME/upload-role")" = user; fi
  echo "$8" >> "$HOME/group-sends"
  cat > "$HOME/group-$8"
  echo '{"ok":true,"data":{"chat_id":"oc_team","message_id":"om_group"}}'
  exit 0
 fi
 role=user
 if [ "$6" = ou_owner ]; then role=bot; fi
 test "$2 $3 $4 $5" = "+messages-send --as $role --user-id"
 test "$7 $9 ${10} ${11}" = "--msg-type --content - --idempotency-key"
 if [ "$8" = "image" ]; then
  test "$(cat "$HOME/upload-role")" = "$role"
  test "$(cat)" = '{"image_key":"img_fixture"}'
  echo "$6 $role" >> "$HOME/images-sent"
  if [ -e "$HOME/fail-send" ]; then exit 1; fi
  echo '{"ok":true,"data":{"message_id":"om_image","chat_id":"oc_chat"}}'
  exit 0
 fi
 if [ "$8" = "file" ]; then
  test "$(cat "$HOME/upload-role")" = "$role"
  test "$(cat)" = '{"file_key":"file_fixture"}'
  echo "$6 ${12}" >> "$HOME/files-sent"
  if [ -e "$HOME/fail-send" ]; then
   echo '{"ok":false,"error":{"type":"api","code":230001,"message":"Invalid parameter: user@example.org ou_sam2 file_fixture Bearer PRIVATE","log_id":"20261224150147ABCDEF","hint":"private-hint"}}' >&2
   exit 1
  fi
  if [ -e "$HOME/bad-receipt" ]; then
   echo '{"ok":true,"data":{"message_id":"om_secret"},"request_id":"trace-987654"}'
   exit 0
  fi
  echo '{"ok":true,"data":{"message_id":"om_file","chat_id":"oc_chat"}}'
  exit 0
 fi
 if [ "$8" = post ]; then
  echo "$6 $role" >> "$HOME/posts"
  cat > "$HOME/post-body"
  if [ -e "$HOME/bad-receipt" ]; then
   echo '{"ok":true,"data":{"message_id":"om_post"}}'
  else
   echo '{"ok":true,"data":{"chat_id":"oc_chat","message_id":"om_post"}}'
  fi
  exit 0
 fi
 test "$8" = "text"
 echo "${12}" >> "$HOME/text-keys"
 echo sent >> "$HOME/sends"
 cat > "$HOME/body"
 if [ "$6" = "ou_owner" ]; then
  sleep .15
  echo '{"data":{"chat_id":"oc_chat","message_id":"om_owner"},"ok":true}'
 else
  test "$6" = "ou_sam2"
  echo '{"chat_id":"oc_sales","message_id":"om_send"}'
 fi;;
*) exit 1;;
esac
