#!/bin/sh
# Register a local bundle through Desktop's own plugin manager.
set -eu
umask 077
cd "$(dirname "$0")/.."
dsh="/Applications/DeepSeek Harness.app/Contents/Resources/runtime/cli/bin/dsh"
[ -x "$dsh" ] || dsh="$HOME$dsh"
fail() { echo "$*" >&2; exit 1; }
[ -x "$dsh" ] || fail "未找到 DeepSeek Harness Desktop。"
profile="${DSH_HOME:-$HOME/.dsh}/profiles/desktop"
[ -f "$profile/package.json" ] || fail "请先运行一次 DeepSeek Harness Desktop，再退出并重试。"
export npm_config_offline=true npm_config_ignore_scripts=true
case "${1:-install}" in
  remove) exec "$dsh" plugin --profile desktop remove mazai ;;
  install|repair) ;;
  *) fail '用法  sh scripts/install-dsh.sh [install|remove]' ;;
esac
action=${1:-install}
version=$("$dsh" --version)
case "$version" in
  0.3.0-rc.[5-9]|0.3.0-rc.[1-9][0-9]*|0.3.[0-9]|0.3.[1-9][0-9]) ;;
  *) fail "不兼容的 DSH 版本 $version，已验证 0.3.0-rc.5。" ;;
esac

# Releases ship the tarball. Source checkouts build it locally.
profile=$(cd "$profile" && pwd)
stage=$(mktemp -d "$profile/.mazai-pack.XXXXXX")
trap 'rm -rf "$stage"' EXIT
if [ -f plugins/dsh/package.json ]; then
  file=$(cd plugins/dsh && npm pack --offline --ignore-scripts --silent --pack-destination "$stage")
else
  set -- plugins/mazai-*.tgz
  [ "$#" -eq 1 ] && [ -f "$1" ] || fail "发行包 plugins 目录应包含一个 mazai-*.tgz。"
  file=${1##*/}
  install -m 600 "$1" "$stage/$file"
fi

# Keep the archive next to the profile lockfile so pnpm can reinstall it later.
target="$profile/$file"
[ ! -L "$target" ] || fail "不覆盖符号链接 $target"
if [ -f "$target" ] && ! cmp -s "$stage/$file" "$target"; then
  # A corrected bundle may have the same version. Preserve the old archive
  # and give pnpm a distinct local dependency for the new contents.
  digest=$(shasum -a 256 "$stage/$file")
  updated="${file%.tgz}-${digest%% *}.tgz"
  mv "$stage/$file" "$stage/$updated"
  file=$updated
  target="$profile/$file"
  [ ! -L "$target" ] || fail "不覆盖符号链接 $target"
fi
if [ -e "$target" ]; then
  cmp -s "$stage/$file" "$target" || fail "同版本压缩包 $file 内容不同，请核对发行包。"
else
  chmod 600 "$stage/$file"
  mv "$stage/$file" "$target"
fi
if [ "$action" = repair ]; then
  # Adding an unchanged file spec alone leaves missing pnpm files missing.
  "$dsh" plugin --profile desktop remove mazai
fi
"$dsh" plugin --profile desktop add "mazai@file:$file" --offline --ignore-scripts
echo "已登记马仔插件。请重新打开 DeepSeek Harness。"
echo "在 DSH 新会话中说「请计算 23 × 17，完成后用马仔把结果发给我」。首次连接时在 Mac 上确认授权。"
echo "如需检查插件状态，请在终端运行 mazai agents。"
