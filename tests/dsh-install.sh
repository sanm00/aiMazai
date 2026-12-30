#!/bin/sh
# Run from the source root or an extracted release. Do not touch the user's profile.
set -eu
HOME=$(mktemp -d /private/tmp/mazai-install.XXXXXX)
export HOME
trap 'rm -rf "$HOME"' EXIT
export DSH_HOME="$HOME/.dsh"
profile="$DSH_HOME/profiles/desktop"
mkdir -p "$profile"
echo '{"name":"test-profile","private":true,"dsh":{"profile":{"bundles":[]}}}' > "$profile/package.json"
# Reproduce migration from a file: dependency with the same version. The
# manager can update package.json without changing its node_modules link.
if [ ! -f plugins/dsh/package.json ]; then
  dsh="/Applications/DeepSeek Harness.app/Contents/Resources/runtime/cli/bin/dsh"
  [ -x "$dsh" ] || dsh="$HOME$dsh"
  for archive in plugins/dsh/mazai-*.tgz; do
    cp "$archive" "$profile/"
    "$dsh" plugin --profile desktop add "mazai@file:${archive##*/}" --offline --ignore-scripts
  done
fi
for action in install install remove; do
  if [ -f plugins/dsh/package.json ]; then
    sh scripts/install-dsh.sh "$action"
  else
    # An end user needs only Desktop and system commands, not npm.
    PATH=/usr/bin:/bin sh scripts/install-dsh.sh "$action"
  fi
  if [ "$action" = remove ]; then
    ! grep -q '"mazai"' "$profile/package.json" || exit 1
    test ! -e "$profile/node_modules/mazai"
  else
    node - "$profile" <<'JS'
const fs = require('node:fs')
const assert = require('node:assert/strict')
const profile = process.argv[2]
const pkg = require(profile + '/package.json')
const installed = profile + '/node_modules/mazai'
const manifest = require(installed + '/package.json')
assert.equal(manifest.name, 'mazai')
const path = require('node:path')
const target = path.join(process.env.HOME, '.mazai/plugins/dsh')
assert.ok(pkg.dependencies.mazai.startsWith('link:'))
assert.equal(path.resolve(profile, pkg.dependencies.mazai.slice(5)), target)
assert.deepEqual(pkg.dsh.profile.bundles, ['mazai'])
assert.equal(fs.realpathSync(installed), target)
JS
    for file in icon.svg index.js session.js cordis.patch.yml package.json locale/en.json locale/zh.json docs/DETAIL.md docs/DETAIL.zh.md; do
      if [ -f plugins/dsh/package.json ]; then
        cmp "plugins/dsh/$file" "$profile/node_modules/mazai/$file"
      else
        tar -xOf plugins/dsh/mazai-*.tgz "package/$file" | cmp - "$profile/node_modules/mazai/$file"
      fi
    done
  fi
done
