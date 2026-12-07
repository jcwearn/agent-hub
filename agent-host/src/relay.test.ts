import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createServer } from 'node:http'
import type { AddressInfo } from 'node:net'
import type { DownFrame } from './protocol.ts'
import { dialWebSocket, Relay, type Socket } from './relay.ts'

class FakeSocket implements Socket {
  sent: Record<string, unknown>[] = []
  closed = false
  onopen: (() => void) | null = null
  onmessage: ((ev: { data: unknown }) => void) | null = null
  onclose: (() => void) | null = null
  onerror: (() => void) | null = null
  send(data: string): void {
    this.sent.push(JSON.parse(data))
  }
  close(): void {
    this.closed = true
    this.onclose?.()
  }
  receive(frame: unknown): void {
    this.onmessage?.({ data: JSON.stringify(frame) })
  }
}

function harness(opts: { maxBuffer?: number } = {}) {
  const sockets: FakeSocket[] = []
  const frames: DownFrame[] = []
  let overflowed = false
  const relay = new Relay({
    url: 'ws://controller/session/ws',
    token: 't',
    hello: () => ({ type: 'hello', resumeId: null, sdkVersion: 'test' }),
    onFrame: (f) => frames.push(f),
    onOverflow: () => (overflowed = true),
    dial: () => {
      const s = new FakeSocket()
      sockets.push(s)
      return s
    },
    minBackoffMs: 1,
    maxBackoffMs: 2,
    log: () => {},
    ...opts,
  })
  return { relay, sockets, frames, overflowed: () => overflowed }
}

const until = async (cond: () => boolean) => {
  for (let i = 0; i < 200 && !cond(); i++) await new Promise((r) => setTimeout(r, 5))
  assert.ok(cond(), 'condition never held')
}

test('sends hello on open and nothing else until welcomed', () => {
  const { relay, sockets } = harness()
  relay.start()
  relay.send({ type: 'delivered', messageId: 1 })
  relay.send({ type: 'delta', message: {} as never })
  sockets[0].onopen!()
  assert.deepEqual(sockets[0].sent, [{ type: 'hello', resumeId: null, sdkVersion: 'test' }])

  sockets[0].receive({ type: 'welcome', acked: 0 })
  // The sequenced frame queued before the welcome goes out; the delta was dropped.
  assert.deepEqual(sockets[0].sent.slice(1), [{ type: 'delivered', messageId: 1, seq: 1 }])
  relay.stop()
})

test('numbers sequenced frames and sends deltas unnumbered', () => {
  const { relay, sockets } = harness()
  relay.start()
  sockets[0].onopen!()
  sockets[0].receive({ type: 'welcome', acked: 0 })
  relay.send({ type: 'state', turn: 'running', tasks: [], mode: 'default' })
  relay.send({ type: 'delta', message: { type: 'stream_event' } as never })
  relay.send({ type: 'delivered', messageId: 9 })
  assert.deepEqual(
    sockets[0].sent.slice(1).map((f) => [f.type, f.seq]),
    [
      ['state', 1],
      ['delta', undefined],
      ['delivered', 2],
    ],
  )
  relay.stop()
})

test('after a reconnect resends only what the controller has not acked', async () => {
  const { relay, sockets } = harness()
  relay.start()
  sockets[0].onopen!()
  sockets[0].receive({ type: 'welcome', acked: 0 })
  for (let i = 1; i <= 4; i++) relay.send({ type: 'delivered', messageId: i })
  sockets[0].receive({ type: 'ack', seq: 1 })
  assert.equal(relay.pending, 3)

  sockets[0].close()
  await until(() => sockets.length === 2)
  relay.send({ type: 'delivered', messageId: 5 }) // while disconnected
  sockets[1].onopen!()
  assert.equal(sockets[1].sent.length, 1, 'only hello before the welcome')
  // The controller had stored up to 2 before the drop.
  sockets[1].receive({ type: 'welcome', acked: 2 })
  assert.deepEqual(
    sockets[1].sent.slice(1).map((f) => f.seq),
    [3, 4, 5],
  )
  sockets[1].receive({ type: 'ack', seq: 5 })
  assert.equal(relay.pending, 0)
  relay.stop()
})

test('passes other frames on and drops malformed ones', () => {
  const { relay, sockets, frames } = harness()
  relay.start()
  sockets[0].onopen!()
  sockets[0].receive({ type: 'welcome', acked: 0 })
  sockets[0].receive({ type: 'user', messageId: 3, text: 'hi' })
  sockets[0].receive({ type: 'user', text: 'no id' })
  sockets[0].onmessage!({ data: '{' })
  sockets[0].receive({ type: 'interrupt' })
  assert.deepEqual(frames, [{ type: 'user', messageId: 3, text: 'hi' }, { type: 'interrupt' }])
  relay.stop()
})

test('reports overflow when the controller acks nothing', () => {
  const { relay, overflowed } = harness({ maxBuffer: 3 })
  relay.start()
  for (let i = 0; i < 3; i++) relay.send({ type: 'delivered', messageId: i })
  assert.equal(overflowed(), false)
  relay.send({ type: 'delivered', messageId: 3 })
  assert.equal(overflowed(), true)
  relay.stop()
})

test('stop ends redialling', async () => {
  const { relay, sockets } = harness()
  relay.start()
  relay.stop()
  await new Promise((r) => setTimeout(r, 20))
  assert.equal(sockets.length, 1)
  assert.ok(sockets[0].closed)
})

test('the real dialer sends the session token as a bearer header', async () => {
  const server = createServer()
  const header = new Promise<string | undefined>((resolve) =>
    server.on('upgrade', (req, sock) => {
      resolve(req.headers.authorization)
      sock.destroy()
    }),
  )
  await new Promise<void>((r) => server.listen(0, '127.0.0.1', r))
  const { port } = server.address() as AddressInfo
  const ws = dialWebSocket(`ws://127.0.0.1:${port}/session/ws`, 'session-token')
  ws.onerror = () => {}
  assert.equal(await header, 'Bearer session-token')
  server.close()
})
