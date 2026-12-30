#!/bin/sh
set -eu
test "$(command -v codex)" = "$0"
case "$1" in
  plugin)
    case "$2 $3" in
      "marketplace add") printf '{"marketplaceName":"mazai-local","installedRoot":"%s"}\n' "$4" ;;
      "add mazai@mazai-local")
        path="$HOME/.mazai/plugins/codex/plugins/mazai"
        version=$(awk -F'"' '/"version"/ {print $4}' "$path/.codex-plugin/plugin.json")
        printf '{"pluginId":"mazai@mazai-local","version":"%s","installedPath":"%s"}\n' "$version" "$path" ;;
      *) exit 1 ;;
    esac ;;
  app-server)
    read -r init
    echo '{"id":1,"result":{}}'
    read -r initialized
    read -r request
    case "$request" in
      *hooks/list*)
        trust=trusted
        if [ -f "$HOME/untrusted" ]; then trust=untrusted; fi
        printf '{"id":2,"result":{"data":[{"hooks":[{"enabled":true,"pluginId":"mazai@mazai-local","eventName":"userPromptSubmit","trustStatus":"%s"}]}]}}\n' "$trust" ;;
      *) echo '{"id":2,"result":{"thread":{"id":"not-a-real-thread"}}}' ;;
    esac ;;
  *) exit 1 ;;
esac
