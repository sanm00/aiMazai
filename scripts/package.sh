#!/bin/sh
# Build local artifacts only. No signing, credentials, tags or publishing.
set -eu
cd "$(dirname "$0")/.."
version=${1:-dev}
case "$version" in
  *[!A-Za-z0-9._-]*|.*|-*) echo "invalid version" >&2; exit 2 ;;
esac
node scripts/check-branding.mjs
mkdir -p dist
stage=$(mktemp -d "$PWD/dist/.package.XXXXXX")
trap 'rm -rf "$stage"' EXIT
export COPYFILE_DISABLE=1
plugin=$(cd plugins/dsh && npm pack --offline --ignore-scripts --silent --pack-destination "$stage")
case "$version" in
  v[0-9]*) [ "$plugin" = "mazai-${version#v}.tgz" ] || {
    echo "Plugin $plugin does not match release $version" >&2
    exit 1
  } ;;
esac
for arch in arm64 amd64; do
  name="mazai-${version}-darwin-${arch}"
  mkdir -p "$stage/$name/plugins/dsh"
  cp -R plugins/codex "$stage/$name/plugins/"
  cp "$stage/$plugin" "$stage/$name/plugins/dsh/"
  install -m 755 scripts/install.command "$stage/$name/安装马仔.command"
  cp docs/install.txt "$stage/$name/安装说明.txt"
  sed 's|docs/install.txt|安装说明.txt|g' README.md > "$stage/$name/README.md"
  for file in LICENSE go.mod README.en.md SECURITY.md CHANGELOG.md CONTRIBUTING.md \
      scripts/install-dsh.sh \
      docs/usage.md docs/development.md docs/host-integration.md examples/config.example.json \
      skills/mazai/SKILL.md skills/mazai/agents/openai.yaml skills/mazai/assets/icon.svg; do
    mkdir -p "$stage/$name/$(dirname "$file")"
    cp "$file" "$stage/$name/$file"
  done
  # Compile with the exact Skill, installer and .tgz shipped in this release.
  cp main.go "$stage/$name/main.go"
  CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" "${GO:-go}" build \
    -trimpath -buildvcs=false -ldflags "-X main.version=$version" -o "$stage/$name/mazai" "$stage/$name/main.go"
  rm "$stage/$name/main.go"
  tar -czf "dist/$name.tar.gz" -C "$stage" "$name"
done
cd dist
shasum -a 256 "mazai-$version-darwin-arm64.tar.gz" "mazai-$version-darwin-amd64.tar.gz" > "mazai-$version-SHA256SUMS"
