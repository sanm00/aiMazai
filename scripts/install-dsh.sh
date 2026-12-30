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
  install) ;;
  *) fail '用法  sh scripts/install-dsh.sh [install|remove]' ;;
esac
version=$("$dsh" --version)
case "$version" in
  0.3.0-rc.[5-9]|0.3.0-rc.[1-9][0-9]*|0.3.[0-9]|0.3.[1-9][0-9]) ;;
  *) fail "不兼容的 DSH 版本 $version，已验证 0.3.0-rc.5。" ;;
esac

# Both hosts register from the same private plugin root. The release tarball
# is transport only. Desktop links the extracted directory, never the checkout.
for path in "$HOME/.mazai" "$HOME/.mazai/plugins" "$HOME/.mazai/plugins/dsh"; do
  [ ! -L "$path" ] || fail "插件目录不能为符号链接 $path"
  [ -d "$path" ] || mkdir "$path"
done
store=$(cd "$HOME/.mazai/plugins/dsh" && pwd -P)
stage=$(mktemp -d "$store/../.mazai-pack.XXXXXX")
trap 'rm -rf "$stage"' EXIT
if [ -f plugins/dsh/package.json ]; then
  file=$(cd plugins/dsh && npm pack --offline --ignore-scripts --silent --pack-destination "$stage")
  archive="$stage/$file"
else
  set -- plugins/dsh/mazai-*.tgz
  [ "$#" -eq 1 ] && [ -f "$1" ] || fail "发行包 plugins/dsh 目录应包含一个 mazai-*.tgz。"
  archive=$1
fi
tar -xzf "$archive" -C "$stage"
for sub in docs locale; do
  [ ! -L "$store/$sub" ] || fail "不覆盖符号链接 $store/$sub"
  [ -d "$store/$sub" ] || mkdir "$store/$sub"
done
for file in icon.svg index.js session.js cordis.patch.yml locale/en.json locale/zh.json docs/DETAIL.md docs/DETAIL.zh.md package.json; do
  target="$store/$file"
  [ ! -L "$target" ] && { [ ! -e "$target" ] || [ -f "$target" ]; } || fail "不覆盖非普通文件 $target"
  chmod 600 "$stage/package/$file"
  mv -f "$stage/package/$file" "$target"
done
# Standalone maintenance installs can also use an already installed CLI.
if [ ! -e "$store/../mazai" ] && [ ! -L "$store/../mazai" ]; then
  cli=$(command -v mazai || true)
  [ -n "$cli" ] || cli="$HOME/.local/bin/mazai"
  case "$cli" in
    /*) if [ -x "$cli" ]; then ln -s "$cli" "$store/../mazai"; fi ;;
  esac
fi
register() {
  "$dsh" plugin --profile desktop add "mazai@link:$store" --offline --ignore-scripts
}
register
# pnpm may update the manifest but keep the old file: installation in
# node_modules. Repair only a stale link using Desktop's own manager.
if [ ! "$profile/node_modules/mazai" -ef "$store" ]; then
  "$dsh" plugin --profile desktop remove mazai
  register
fi
[ "$profile/node_modules/mazai" -ef "$store" ] || fail "DSH 插件目录校验失败"
echo "已登记马仔插件。请重新打开 DeepSeek Harness。"
echo "在 DSH 新会话中说「请计算 23 × 17，完成后用马仔把结果发给我」。首次连接时在 Mac 上确认授权。"
echo "如需检查插件状态，请在终端运行 mazai agents。"
