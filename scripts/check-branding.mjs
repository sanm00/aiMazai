// Check the actual host resources before packaging or installing a release.
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'

const read = file => readFileSync(file, 'utf8')
const json = file => JSON.parse(read(file))
const codexRoot = 'plugins/codex/plugins/mazai'
const skillRoot = 'skills/mazai'
const codex = json(codexRoot + '/.codex-plugin/plugin.json')
const dsh = json('plugins/dsh/package.json')
const zh = json('plugins/dsh/locale/zh.json').meta
const en = json('plugins/dsh/locale/en.json').meta
const skill = read(skillRoot + '/agents/openai.yaml')
const release = read('main.go').match(/^var version = "v([^"]+)"$/m)[1]

assert.equal(codex.version, release, 'Codex version must match Mazai')
assert.equal(dsh.version, release, 'DSH version must match Mazai')
assert.ok(read(skillRoot + '/SKILL.md').startsWith('---\nname: mazai\nmetadata:\n  version: "' + release + '"\n'))
assert.equal(codex.name, 'mazai')
assert.equal(dsh.name, codex.name)
for (const title of [codex.interface.displayName, en.title, zh.title,
  json('plugins/codex/.agents/plugins/marketplace.json').interface.displayName]) {
  assert.equal(title, 'Mazai')
}
assert.equal(codex.interface.shortDescription, zh.description)
assert.equal(codex.description, en.description)
assert.equal(dsh.description, en.description)
assert.ok(skill.includes('display_name: "Mazai"'))
assert.ok(skill.includes('short_description: "' + zh.description + '"'))

const icon = read('plugins/dsh/' + dsh.icon)
assert.ok(icon.startsWith('<svg ') && Buffer.byteLength(icon) <= 256 * 1024)
for (const field of ['logo', 'composerIcon']) {
  assert.equal(read(codexRoot + '/' + codex.interface[field]), icon)
}
for (const field of ['icon_small', 'icon_large']) {
  assert.ok(skill.includes(field + ': "./assets/icon.svg"'))
}
assert.equal(read(skillRoot + '/assets/icon.svg'), icon)
