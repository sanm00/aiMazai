#!/bin/sh
# Finder launches .command files with an arbitrary current directory.
set -eu
cd "$(dirname "$0")"
fail() { echo "$*" >&2; exit 1; }
[ -x ./mazai ] || fail "请完整解压马仔发行包。"
existing=$(command -v mazai || true)
target="${existing:-$HOME/.local/bin/mazai}"
case "$target" in
  "$HOME"/*) ;;
  *) fail "已有系统级 mazai，请先在原安装位置更新，再运行 mazai init。" ;;
esac
dir=$(dirname "$target")
mkdir -p "$dir"
[ ! -L "$target" ] || fail "请使用原有安装工具更新 mazai 符号链接，再执行 mazai init。"
if [ -e "$target" ]; then
  [ -f "$target" ] && [ -x "$target" ] || fail "安装路径已被占用 $target"
  case "$("$target" --version)" in
    "mazai "*) ;;
    *) fail "检测到其他同名程序，保留 $target" ;;
  esac
fi
if ! cmp -s ./mazai "$target"; then
  tmp=$(mktemp "$dir/.mazai.XXXXXX")
  trap 'rm -f "$tmp"' EXIT
  install -m 755 ./mazai "$tmp"
  mv -f "$tmp" "$target"
  trap - EXIT
fi
echo "已安装 $target"
case ":$PATH:" in
  *":$dir:"*) ;;
  *)
    # Do not change the user's shell profile. The shared Skill also knows this location.
    echo '若要在新终端中直接使用 mazai，请将 ~/.local/bin 加入 PATH。'
    export PATH="$dir:$PATH"
    ;;
esac
"$target" init
# Only Finder/interactive terminal users get a menu. Never pick a host by discovery.
if [ ! -t 0 ] || [ ! -t 1 ]; then exit 0; fi
echo
echo "选择要安装的宿主组件（直接回车跳过）"
echo "  1  Codex"
echo "  2  DeepSeek Harness（请先打开过一次并退出）"
echo "  3  两者都安装"
printf '请选择 [1/2/3]：'
IFS= read -r choice || exit 0
case "$choice" in
  1) "$target" agents init codex ;;
  2) "$target" agents init dsh ;;
  3) "$target" agents init codex dsh ;;
  *) echo "已跳过宿主安装。"; exit 0 ;;
esac
printf '现在初始化飞书渠道吗？缺少飞书 CLI 时会下载安装。[y/N] '
IFS= read -r answer || exit 0
case "$answer" in
  y|Y) exec "$target" channels init feishu ;;
  *) echo "未更改飞书绑定。" ;;
esac
