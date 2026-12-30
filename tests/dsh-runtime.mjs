// The shipped Desktop runtime runs as Node with an isolated HOME. Only the
// model and the person answering the question are simulated inside this host.
import { createInterface } from 'node:readline'
import { pathToFileURL } from 'node:url'
import { setTimeout as delay } from 'node:timers/promises'

const packages = '/Applications/DeepSeek Harness.app/Contents/Resources/app.asar/dsh/node_modules/@deepseek-ai/'
const pkg = name => import(packages + name + '/lib/index.js')
const { Context } = await pkg('cordis')
const { LlmAdapter, createUserMessage } = await pkg('dsh-llm')
const { loadProfileDirectory, readPluginMeta } = await pkg('dsh-app-boot')
const meta = readPluginMeta('mazai', pathToFileURL(process.env.DSH_HOME + '/profiles/desktop/package.json').href)
for (const language of ['zh', 'en']) {
  if (meta?.error || meta?.title?.[language] !== 'Mazai' || !meta?.description?.[language]) {
    throw Error('DSH could not resolve plugin display metadata for ' + language)
  }
}
if (!meta.icon?.startsWith('data:image/svg+xml;base64,')) throw Error('DSH did not load the Mazai icon')
const ctx = new Context()

async function mount(mod, config = {}) {
  const plugin = typeof mod === 'string' ? await pkg('dsh-' + mod) : mod
  const fiber = ctx.plugin(plugin.default ?? plugin, config)
  await fiber.await()
  return fiber
}

let releaseOther
const otherConnected = new Promise(resolve => { releaseOther = resolve })
class SimulatedModel extends LlmAdapter {
  async *stream(opts) {
    const text = '**answer** ' + opts.messages.filter(m => m.role === 'user' && !m.content[0].text.startsWith('<system-reminder>')).map(m => m.content[0].text).join('|')
    if (text === '**answer** private') await otherConnected
    await delay(320)
    const result = opts.messages.find(m => m.role === 'tool')
    if (text === '**answer** 马仔接管' && !result) {
      const args = JSON.stringify({ questions: [{
        id: 'go', question: 'Continue this synthetic test?',
        options: [{ label: 'Yes', description: 'Continue' }, { label: 'No', description: 'Stop' }]
      }] })
      const block = { type: 'tool-call', id: 'ask-id', name: 'ask_user_question', arguments: args }
      yield { type: 'block-start', index: 0, blockType: 'tool-call' }
      yield { type: 'tool-call-delta', index: 0, id: block.id, name: block.name, argumentsDelta: args }
      yield { type: 'block-end', index: 0, block }
      yield { type: 'finish', reason: { kind: 'tool-calls' } }
      return
    }
    if (text === '**answer** 马仔接管' && !JSON.stringify(result.content).includes('Yes')) throw Error('missing answer')
    yield { type: 'block-start', index: 0, blockType: 'text' }
    yield { type: 'text-delta', index: 0, text }
    yield { type: 'block-end', index: 0, block: { type: 'text', text } }
    yield { type: 'finish', reason: { kind: 'stop' } }
  }
}

for (const mod of ['session-store', 'session-persistence-jsonl', 'session-data-persisted', 'session-projection',
  'agent', 'system-prompt', 'tools', 'tool-registry-native', 'llm', 'agent-loop', 'fs-local',
  'working-directory', 'user-questions', 'tool-ask-user']) {
  await mount(mod, mod === 'session-persistence-jsonl' ? { root: process.env.HOME + '/sessions' } : {})
}

// Real Desktop persists host reminders as user/message after the actual input.
await mount('time-context', { refreshIntervalMs: 0 })

let asks = 0, answer
const confirmed = new Promise(resolve => { answer = resolve })
await mount({
  name: 'fixture', inject: ['llm'],
  apply(c) {
    c.llm.registerAdapter(['sim'], new SimulatedModel())
    c.on('user-questions/request', async req => {
      if (req.questions[0].id !== 'go') throw Error('question mismatch')
      await confirmed
      asks++
      return { answers: [{ id: 'go', selected: ['Yes'] }] }
    })
  }
})

const profile = loadProfileDirectory('dsh', process.env.DSH_HOME + '/profiles/desktop', packages + 'dsh/package.json')
if (profile.skippedBundles.length || profile.layers.length !== 1 || profile.layers[0].patches.length !== 1) {
  throw Error('DSH failed to load local bundle')
}
const fiber = await mount(await import(profile.layers[0].packageDir + '/index.js'))
const create = sessionId => ctx.agents.create({
  sessionId, meta: { cwd: process.cwd() }, agentOptions: { provider: 'sim', model: 'local' }
})
const user = text => createUserMessage({ source: { kind: 'user' }, content: [{ type: 'text', text }] })
const active = await create('only-fixture')
const other = await create('other-fixture')
active.agent.followup(user('马仔接管'))
other.agent.followup(user('private'))
while (active.agent.session.seq <= 4 || other.agent.session.seq <= 4) await delay(5)
const history = await active.agent.session.readEvents(0, active.agent.session.seq)
if (!history.some(e => e.type === 'user/message' && e.data.source.kind === 'time-context')) {
  throw Error('Expected Desktop time context after user input')
}
console.log('READY')

for await (const op of createInterface({ input: process.stdin })) {
  if (op === 'connected') releaseOther()
  if (op === 'answer') answer()
  if (op === 'local') active.agent.followup(user('local'))
  if (op === 'dispose') await active.dispose()
  if (op === 'end') break
  console.log('ok')
}
if (asks !== 1) throw Error('expected exactly one mid-turn confirmation')
await fiber.dispose()
await other.dispose()
if (ctx.agents.get(active.agent.id)) await active.dispose()
process.exit(0)
