import assert from 'node:assert/strict'
import test from 'node:test'
import { nativeInput } from '../plugins/dsh/index.js'
import { Session } from '../plugins/dsh/session.js'

const text = value => [{ type: 'text', text: value }]
const message = (id, value) => ({ id, source: { kind: 'user' }, content: text(value) })
const reply = { ClientID: 'incoming', Text: '继续 **测试**' }

function fixture() {
  const log = []
  const append = (type, data) => log.push({ seq: log.length, type, data })
  const session = {
    id: 'active', header: {}, firstLifecycleSeq: 0,
    get seq() { return log.length },
    async readEvents(from, to) { return log.slice(from, to) }
  }
  const inbox = {
    nextTurn: [], nextStep: [],
    remove(id) {
      const index = this.nextTurn.findIndex(m => m.id === id)
      if (index < 0) return false
      this.nextTurn.splice(index, 1)
      return true
    }
  }
  const agent = { id: session.id, status: 'idle', session, inbox, followup: m => inbox.nextTurn.push(m) }
  const ctx = {
    agents: { get: id => id === agent.id ? agent : undefined },
    workingDirectory: { get: () => '/project', host: () => undefined }
  }
  const instances = new WeakMap()
  const connect = () => new Session(ctx, session.id, instances)
  const finish = (kind = 'completed') => {
    append('assistant/message', { message: { content: [{ type: 'reasoning', text: 'private' }, ...text('**done**')] } })
    append('turn/end', { turn: 8, reason: { kind } })
  }
  append('turn/start', { turn: 8 })
  append('user/message', message('local', 'question'))
  return { connect, log, append, finish, inbox, agent, ctx }
}

test('only the last successful assistant text is forwarded, even across event pages', async () => {
  const { connect, append, finish } = fixture()
  append('assistant/message', { message: { content: text('progress') } })
  for (let i = 0; i < 75; i++) append('step/start', {})
  const stream = connect()
  assert.equal((await stream.read()).Final, '')
  finish()
  assert.equal((await stream.read()).Final, '**done**')
  assert.deepEqual(await connect().read(), await stream.read())
})

test('a delayed answer must match a pending call in this turn, exactly once', async () => {
  const { connect, append, inbox } = fixture()
  const stream = connect()
  const before = await stream.read()
  const callId = 'question-1'
  append('tool/call', { name: 'ask_user_question', callId })
  append('tool/result', { message: { toolCallId: callId, content: text(JSON.stringify({ pending: true, callId })) } })
  const answer = { ...message('answer', 'yes'), source: { kind: 'user-question-reply', outcome: 'answered', callId } }
  inbox.nextStep.push(answer)
  assert.deepEqual(await stream.read(), before)
  append('user/message', inbox.nextStep.pop())
  assert.deepEqual(await stream.read(), before)
  append('user/message', answer)
  assert.equal((await stream.read()).Inputs.length, 2)
})

test('withdraw matches the pending item, preserving edits and unrelated messages', async () => {
  const { connect, inbox, finish } = fixture()
  finish()
  const stream = connect()
  await stream.read()
  const item = stream.submit(reply)
  assert.deepEqual((await stream.read()).Queue, [item])
  assert.throws(() => stream.submit(reply))
  assert.throws(() => stream.withdraw({ ...item, Input: { ...reply, ClientID: 'wrong' } }))
  assert.throws(() => stream.withdraw({ ...item, QueueID: 'wrong' }))
  inbox.nextTurn[0].content = text('edited')
  assert.notDeepEqual((await stream.read()).Queue, [item])
  assert.throws(() => stream.withdraw(item))
  inbox.nextTurn[0].content = text(reply.Text)
  inbox.nextTurn.unshift(message('unrelated', reply.Text))
  stream.withdraw(item)
  assert.equal(inbox.nextTurn[0].id, 'unrelated')
  assert.equal(inbox.nextTurn.length, 1)
})

test('disconnect drops only an unedited, unclaimed followup', async () => {
  for (const edited of [true, false]) {
    const { connect, inbox, finish } = fixture()
    finish()
    const stream = connect()
    await stream.read()
    stream.submit(reply)
    if (edited) inbox.nextTurn[0].content = text('local')
    stream.close()
    assert.equal(inbox.nextTurn.length, edited ? 1 : 0)
  }
})

test('readers share remote input identity, but not withdrawal rights', async () => {
  const { connect, inbox, finish, append } = fixture()
  finish()
  const owner = connect()
  await owner.read()
  const item = owner.submit(reply)
  const reader = connect()
  assert.deepEqual((await reader.read()).Queue, [item])
  assert.throws(() => reader.withdraw(item))
  reader.close()
  assert.equal(inbox.nextTurn.length, 1)
  append('turn/start', { turn: 9 })
  append('user/message', inbox.nextTurn.pop())
  assert.deepEqual((await owner.read()).Inputs, [reply])
  assert.deepEqual(await connect().read(), await owner.read())
  append('user/message', message('other', reply.Text))
  const snapshot = await connect().read()
  assert.notDeepEqual(snapshot.Inputs[1], reply)
  assert.deepEqual(snapshot, await owner.read())
  owner.close()
  assert.deepEqual(await connect().read(), snapshot)
})

test('fast claim, cancellation, stale cursor and event gaps', async () => {
  const { connect, inbox, append, finish, log } = fixture()
  finish()
  const stream = connect()
  await stream.read()
  const other = connect()
  await other.read()
  stream.submit(reply)
  append('turn/start', { turn: 9 })
  append('user/message', inbox.nextTurn.pop())
  assert.throws(() => other.submit(reply))
  assert.deepEqual((await stream.read()).Inputs, [reply])
  append('assistant/message', { message: { content: text('partial') } })
  append('turn/end', { turn: 9, reason: { kind: 'cancelled' } })
  assert.equal((await stream.read()).Final, '')
  assert.equal((await stream.read()).Status, 'failed')
  log.push({ type: 'step/start', seq: log.length + 1 })
  await assert.rejects(stream.read())
})

test('reject subagents, remote hosts, changed project and replaced active session', async () => {
  const { connect, agent, ctx } = fixture()
  const stream = connect()
  assert.equal(stream.instance, connect().instance)
  assert.notEqual(stream.instance, new Session(ctx, agent.id, new WeakMap()).instance)
  agent.session.header.origin = 'subagent'
  assert.throws(connect)
  delete agent.session.header.origin
  ctx.workingDirectory.host = () => ({ id: 'remote' })
  assert.throws(connect)
  ctx.workingDirectory.host = () => undefined
  ctx.workingDirectory.get = () => '/another'
  await assert.rejects(stream.read())
  ctx.workingDirectory.get = () => '/project'
  ctx.agents.get = () => ({ ...agent })
  await assert.rejects(stream.read())
})

test('the native event identifies only a local user prompt on the same instance', () => {
  const { ctx, agent } = fixture()
  const instances = new WeakMap()
  const input = message('m', '马仔接管')
  const event = nativeInput(ctx, instances, agent, input)
  const session = new Session(ctx, agent.id, instances)
  assert.equal(event.instance, session.instance)
  assert.equal(event.digest, session.input(input).Text)
  assert.equal(event.message, 'm')
  assert.equal(event.cwd, '/project')
  assert.equal(nativeInput(ctx, instances, agent, { ...input, source: { kind: 'user-question-reply' } }), undefined)
  assert.equal(nativeInput(ctx, instances, agent, message('x', 'hello')), undefined)
  session.shared.remote = { id: 'm' }
  assert.equal(nativeInput(ctx, instances, agent, input), undefined)
  agent.session.header.origin = 'subagent'
  assert.throws(() => nativeInput(ctx, instances, agent, message('sub', '马仔接管')))
})

test('Desktop reminders do not replace the approved input or mask a local steer', async () => {
  const { connect, append } = fixture()
  const stream = connect()
  const original = structuredClone(await stream.read())
  for (const kind of ['runtime-context', 'ptc-mode', 'skill-catalog', 'time-context', 'agent-instructions']) {
    append('user/message', { ...message(kind, 'host metadata'), source: { kind } })
  }
  assert.deepEqual(await stream.read(), original)
  assert.deepEqual(await connect().read(), original)
  append('user/message', message('steer', '<system-reminder>local edit</system-reminder>'))
  append('user/message', { ...message('clock', 'time'), source: { kind: 'time-context' } })
  assert.equal((await stream.read()).Inputs.at(-1).ClientID, 'local:steer')
  append('user/message', { ...message('new', 'unknown'), source: { kind: 'unrecognized' } })
  assert.equal((await stream.read()).Inputs.at(-1).ClientID, 'local:new')
})
