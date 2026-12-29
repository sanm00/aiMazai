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
const name = 'mazai-' + manifest.version + '.tgz'
assert.equal(manifest.name, 'mazai')
assert.equal(pkg.dependencies.mazai, 'file:' + name)
assert.deepEqual(pkg.dsh.profile.bundles, ['mazai'])
assert.ok(fs.realpathSync(installed).startsWith(fs.realpathSync(profile) + '/'))
const archive = fs.readFileSync(profile + '/' + name)
if (fs.existsSync('plugins/' + name)) assert.deepEqual(archive, fs.readFileSync('plugins/' + name))
JS
    for file in index.js session.js cordis.patch.yml package.json locale/en.json locale/zh.json docs/DETAIL.md docs/DETAIL.zh.md; do
      tar -xOf "$profile"/mazai-*.tgz "package/$file" | cmp - "$profile/node_modules/mazai/$file"
    done
  fi
done
