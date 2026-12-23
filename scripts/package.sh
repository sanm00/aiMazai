#!/bin/sh
# Build local artifacts only. No signing, credentials, tags or publishing.
set -eu
cd "$(dirname "$0")/.."
version=${1:-dev}
case "$version" in
  *[!A-Za-z0-9._-]*|.*|-*) echo "invalid version" >&2; exit 2 ;;
esac
mkdir -p dist
stage=$(mktemp -d "$PWD/dist/.package.XXXXXX")
trap 'rm -rf "$stage"' EXIT
export COPYFILE_DISABLE=1
for arch in arm64 amd64; do
  name="mazai-${version}-darwin-${arch}"
  mkdir "$stage/$name"
  CGO_ENABLED=0 GOOS=darwin GOARCH="$arch" "${GO:-go}" build \
    -trimpath -buildvcs=false -ldflags "-X main.version=$version" -o "$stage/$name/mazai" .
  for file in LICENSE go.mod README.md README.en.md SECURITY.md CHANGELOG.md CONTRIBUTING.md \
      docs/usage.md docs/development.md examples/config.example.json examples/hooks.example.json \
      skills/mazai/SKILL.md skills/mazai/agents/openai.yaml; do
    mkdir -p "$stage/$name/$(dirname "$file")"
    cp "$file" "$stage/$name/$file"
  done
  tar -czf "dist/$name.tar.gz" -C "$stage" "$name"
done
cd dist
shasum -a 256 "mazai-$version-darwin-arm64.tar.gz" "mazai-$version-darwin-amd64.tar.gz" > "mazai-$version-SHA256SUMS"
