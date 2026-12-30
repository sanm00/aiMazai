import { createHash, randomUUID } from 'node:crypto'
import { isAbsolute } from 'node:path'
import { setTimeout as delay } from 'node:timers/promises'

function check(condition) {
  if (!condition) throw new Error('Unavailable DSH session')
}

function digest(text) {
  return createHash('sha256').update(text).digest('hex')
}

function plainText(message) {
  if (message.source.kind === 'user' && message.content.length === 1 &&
      message.content[0].type === 'text') return message.content[0].text
}

// Desktop appends its own context to the turn using user/message events.
// Only these host-owned sources are metadata. A user's text (even if it
// looks like a reminder), unknown sources and unmatched answers still count.
const hostContext = new Set([
  'runtime-context', 'ptc-mode', 'skill-catalog', 'time-context', 'agent-instructions'
])

function matches(message, item) {
  return item && message.id === item.QueueID && plainText(message) === item.Input.Text
}

function pendingResult(message) {
  if (message.isError || message.content.length !== 1 || message.content[0].type !== 'text') return false
  try {
    const result = JSON.parse(message.content[0].text)
    return result.pending === true && result.callId === message.toolCallId
  } catch {
    return false
  }
}

// Each stream owns just one cursor and at most one unclaimed followup.
// The host owns the session, including its history and lifetime.
export class Session {
  constructor(ctx, id, instances) {
    this.ctx = ctx
    this.agent = ctx.agents.get(id)
    check(this.agent?.id === id && this.agent.session.id === id &&
      this.agent.session.header.origin !== 'subagent')
    this.project = ctx.workingDirectory.get(this.agent.session)
    check(isAbsolute(this.project))
    this.validate()
    if (!instances.has(this.agent)) instances.set(this.agent, { id: randomUUID() })
    this.shared = instances.get(this.agent)
    this.instance = this.shared.id
  }

  validate() {
    const { agent, ctx } = this
    check(!this.closed && ctx.agents.get(agent.id) === agent &&
      !ctx.workingDirectory.host(agent.session) && ctx.workingDirectory.get(agent.session) === this.project)
  }

  input(message) {
    check(message.id)
    // Keep just the last submission's identity across readers, even when the
    // originating reader closes during a steer. Withdrawal stays stream-local.
    const remote = this.shared.remote
    if (message.id === remote?.id) {
      const text = plainText(message)
      if (typeof text === 'string' && digest(text) === remote.digest) {
        return { ClientID: remote.clientID, Text: text }
      }
    }
    // A fingerprint suffices to detect local edits, including non-text blocks.
    return { ClientID: 'local:' + message.id,
      Text: digest(JSON.stringify(message.content)) }
  }

  isAnswer(message) {
    const source = message.source
    return this.status === 'inProgress' && source.kind === 'user-question-reply' &&
      source.outcome === 'answered' && this.questions.get(source.callId) === 'pending'
  }

  consume({ type, data, seq }) {
    check(seq === this.cursor)
    this.cursor++
    switch (type) {
      case 'turn/start':
        check(Number.isSafeInteger(data.turn) && (this.turn === undefined || data.turn === this.turn + 1))
        this.turn = data.turn
        this.inputs = []
        this.questions = new Map()
        this.final = ''
        this.status = 'inProgress'
        break
      case 'tool/call':
        this.final = ''
        if (data.name === 'ask_user_question') this.questions.set(data.callId, 'open')
        break
      case 'tool/result': {
        const id = data.message.toolCallId
        if (this.questions.get(id) === 'open') {
          if (!data.error && pendingResult(data.message)) this.questions.set(id, 'pending')
          else this.questions.delete(id)
        }
        break
      }
      case 'user/message':
        if (hostContext.has(data.source?.kind)) break
        this.final = ''
        if (this.isAnswer(data)) this.questions.delete(data.source.callId)
        else this.inputs.push(this.input(data))
        break
      case 'assistant/message': {
        const blocks = data.message.content
        this.final = !data.interrupted && !blocks.some(b => b.type === 'tool-call')
          ? blocks.filter(b => b.type === 'text').map(b => b.text).join('') : ''
        break
      }
      case 'turn/end':
        check(data.turn === this.turn && this.status === 'inProgress')
        this.status = data.reason.kind === 'completed' ? 'completed' : 'failed'
        break
    }
  }

  // Locate the current turn once, then consume only newly committed events.
  async update(end) {
    const session = this.agent.session
    if (this.cursor === undefined) {
      const floor = session.firstLifecycleSeq
      for (let to = end; to > floor;) {
        const from = Math.max(floor, to - 64)
        const events = await session.readEvents(from, to)
        const start = events.findLast(e => e.type === 'turn/start')
        if (start) {
          this.cursor = start.seq
          break
        }
        to = from
      }
    }
    check(this.cursor <= end)
    while (this.cursor < end) {
      const to = Math.min(this.cursor + 64, end)
      for (const event of await session.readEvents(this.cursor, to)) this.consume(event)
      check(this.cursor === to)
    }
  }

  async read() {
    // A turn can be visible before the host commits its first user message.
    for (let n = 0; n < 100; n++) {
      this.validate()
      await this.update(this.agent.session.seq)
      this.validate()
      if (this.inputs.length && this.cursor === this.agent.session.seq) {
        const { nextStep, nextTurn } = this.agent.inbox
        const queue = [...nextStep.filter(m => !this.isAnswer(m)), ...nextTurn]
        return { Project: this.project, Turn: String(this.turn), Previous: String(this.turn - 1),
          Inputs: this.inputs, Status: this.status, Final: this.status === 'completed' ? this.final : '',
          Queue: queue.map(m => ({ QueueID: m.id, Input: this.input(m) })) }
      }
      await delay(10)
    }
    check(false)
  }

  submit(input) {
    this.validate()
    const { inbox, session } = this.agent
    check(this.status === 'completed' && this.agent.status === 'idle' && session.seq === this.cursor &&
      !inbox.nextStep.length && !inbox.nextTurn.length && this.submitted !== this.turn &&
      typeof input.ClientID === 'string' && input.ClientID && typeof input.Text === 'string' &&
      input.Text.trim() && Buffer.byteLength(input.Text) <= 16384)
    const id = randomUUID()
    this.item = { QueueID: id, Input: { ...input } }
    this.shared.remote = { id, clientID: input.ClientID, digest: digest(input.Text) }
    this.submitted = this.turn
    this.agent.followup({ id, role: 'user', source: { kind: 'user' },
      content: [{ type: 'text', text: input.Text }] })
    return this.item
  }

  withdraw({ QueueID, Input }) {
    const { inbox } = this.agent
    check(this.item?.QueueID === QueueID && this.item.Input.ClientID === Input.ClientID &&
      this.item.Input.Text === Input.Text && inbox.nextTurn.some(m => matches(m, this.item)))
    check(inbox.remove(QueueID))
    if (this.shared.remote?.id === QueueID) delete this.shared.remote
    this.item = undefined
  }

  close() {
    this.closed = true
    if (this.item) {
      try { this.withdraw(this.item) } catch { /* Already claimed, edited or disposed. */ }
    }
  }
}
