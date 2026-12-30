import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { chmodSync, lstatSync, mkdirSync, unlinkSync } from 'node:fs'
import { request } from 'node:http'
import { createConnection, createServer } from 'node:net'
import { homedir } from 'node:os'
import { join } from 'node:path'
import { Session } from './session.js'

export const name = 'mazai'
export const inject = ['agents', 'workingDirectory']
const dir = join(homedir(), '.mazai')
const path = join(dir, 'dsh.sock')
const service = join(dir, 'bridge.sock')

function privateFile(file, directory = false) {
  const st = lstatSync(file)
  if (st.uid !== process.getuid() || st.mode & 0o077 ||
      !(directory ? st.isDirectory() : st.isSocket())) throw new Error('Unsafe Mazai path')
  return st
}

// Only the running Mazai service can redeem a single-use, session-bound ticket.
async function verify(msg) {
  if (!/^[0-9a-f]{64}$/.test(msg.Ticket) || typeof msg.Session !== 'string') return false
  privateFile(service)
  const req = request({ socketPath: service, path: '/dsh/v1/verify', method: 'POST', agent: false })
  req.setTimeout(3000, () => req.destroy(new Error('Timeout')))
  const result = once(req, 'response')
  req.end(JSON.stringify(msg))
  const [res] = await result
  res.on('error', () => {})
  res.resume()
  return res.statusCode === 204
}

function serve(ctx, socket, instances) {
  let session, buffer = '', busy = false
  socket.setEncoding('utf8')
  socket.setTimeout(15000, () => socket.destroy())
  socket.on('error', () => socket.destroy())
  socket.on('close', () => session?.close())
  socket.on('data', async chunk => {
    buffer += chunk
    if (busy || buffer.length > 128 * 1024) return socket.destroy()
    if (!buffer.includes('\n')) return
    busy = true
    try {
      const msg = JSON.parse(buffer)
      buffer = ''
      if (msg.Version !== 1) throw new Error()
      const result = { Version: 1, OK: true }
      if (!session && msg.Op === 'ping') return socket.end(JSON.stringify(result) + '\n')
      if (!session && msg.Op === 'open' && await verify(msg)) {
        if (socket.destroyed) return
        session = new Session(ctx, msg.Session, instances)
        socket.setTimeout(0)
      } else if (session && msg.Op === 'read') result.Snapshot = await session.read()
      else if (session && msg.Op === 'submit') result.Item = session.submit(msg.Input)
      else if (session && msg.Op === 'withdraw') session.withdraw(msg)
      else throw new Error()
      result.Instance = session.instance
      socket.write(JSON.stringify(result) + '\n')
      busy = false
    } catch {
      socket.destroy()
    }
  })
}

async function clearStale() {
  const st = lstatSync(path, { throwIfNoEntry: false })
  if (!st) return
  privateFile(path)
  const probe = createConnection(path)
  try {
    await once(probe, 'connect')
    throw new Error('Already running')
  } catch (err) {
    if (err.code !== 'ECONNREFUSED' || privateFile(path).ino !== st.ino) throw err
    unlinkSync(path)
  } finally {
    probe.destroy()
  }
}

// Observe admission before the model takes a step. The plugin never opens
// a remote connection. Only a subsequent connect can claim this decision.
export function nativeInput(ctx, instances, agent, message) {
  if (message?.source?.kind !== 'user' || message.content?.length !== 1 ||
      message.content[0].type !== 'text' || !/马仔|mazai/i.test(message.content[0].text) ||
      instances.get(agent)?.remote?.id === message.id) return
  const local = new Session(ctx, agent.id, instances)
  if (local.agent !== agent) return
  const input = local.input(message)
  return { hook_event_name: 'agent/inbox/inserted', session_id: agent.id,
    instance: local.instance, cwd: local.project, message: message.id,
    digest: input.Text, prompt: message.content[0].text }
}

function prepare(ctx, instances, { agent, message }) {
  try {
    const event = nativeInput(ctx, instances, agent, message)
    if (!event) return
    const child = spawn(join(dir, 'plugins', 'mazai'), ['_prompt', 'deepseek'], {
      stdio: ['pipe', 'ignore', 'ignore'], timeout: 30000
    })
    child.on('error', () => {})
    child.stdin.on('error', () => {})
    child.stdin.end(JSON.stringify(event))
  } catch { /* Fall back to the normal Skill flow on unsupported sessions. */ }
}

export async function apply(ctx) {
  const instances = new WeakMap()
  const sockets = new Set()
  const server = createServer(socket => {
    sockets.add(socket)
    socket.on('close', () => sockets.delete(socket))
    serve(ctx, socket, instances)
  })
  const shutdown = () => {
    for (const socket of sockets) socket.destroy()
    if (server.listening) server.close()
  }
  try {
    mkdirSync(dir, { mode: 0o700, recursive: true })
    privateFile(dir, true)
    await clearStale()
    server.listen(path)
    await once(server, 'listening')
    server.on('error', shutdown)
    chmodSync(path, 0o600)
    ctx.on('agent/inbox/inserted', event => prepare(ctx, instances, event))
    ctx.on('dispose', shutdown)
  } catch {
    shutdown()
    console.warn('Mazai bridge unavailable. Check mazai agents.')
  }
}
