// The WebSocket link to the controller. The pod dials out, so it needs no
// inbound port, and it redials for as long as it runs: the controller restarts
// (Recreate strategy) and the pod must outlive that.
import {
  type DeltaFrame,
  type FilesResultFrame,
  type DownFrame,
  type HelloFrame,
  parseDown,
  type SequencedUpFrame,
} from './protocol.ts'

/** The part of a WebSocket the relay uses, so tests can supply a fake. */
export interface Socket {
  send(data: string): void
  close(): void
  onopen: (() => void) | null
  onmessage: ((ev: { data: unknown }) => void) | null
  onclose: (() => void) | null
  onerror: (() => void) | null
}

export type Dial = (url: string, token: string) => Socket

/** Node's built-in WebSocket, which accepts headers as a non-standard init. */
export const dialWebSocket: Dial = (url, token) =>
  new WebSocket(url, {
    headers: { Authorization: `Bearer ${token}` },
  } as unknown as string[]) as unknown as Socket

// Omit<> over a union, member by member.
type Unsequenced<F> = F extends unknown ? Omit<F, 'seq'> : never
export type Outgoing = Unsequenced<SequencedUpFrame> | DeltaFrame | FilesResultFrame

export interface RelayOptions {
  url: string
  token: string
  hello: () => HelloFrame
  onFrame: (frame: DownFrame) => void
  /** More unacked frames than this means the controller is gone for good. */
  onOverflow: () => void
  dial?: Dial
  maxBuffer?: number
  minBackoffMs?: number
  maxBackoffMs?: number
  log?: (msg: string) => void
}

export class Relay {
  #opts: Required<Omit<RelayOptions, 'log'>> & { log: (msg: string) => void }
  #seq = 0
  #unacked: SequencedUpFrame[] = []
  #socket: Socket | null = null
  /** True between the welcome and the socket closing. */
  #ready = false
  #backoff: number
  #timer: ReturnType<typeof setTimeout> | null = null
  #stopped = false

  constructor(opts: RelayOptions) {
    this.#opts = {
      dial: dialWebSocket,
      maxBuffer: 10_000,
      minBackoffMs: 500,
      maxBackoffMs: 30_000,
      log: (msg) => console.error(`relay: ${msg}`),
      ...opts,
    }
    this.#backoff = this.#opts.minBackoffMs
  }

  start(): void {
    this.#connect()
  }

  stop(): void {
    this.#stopped = true
    if (this.#timer) clearTimeout(this.#timer)
    this.#socket?.close()
  }

  /** Frames not yet acknowledged, for tests and for draining before exit. */
  get pending(): number {
    return this.#unacked.length
  }

  send(frame: Outgoing): void {
    if (frame.type === 'delta' || frame.type === 'files_result') {
      if (this.#ready) this.#socket!.send(JSON.stringify(frame))
      return
    }
    const f = { ...frame, seq: ++this.#seq } as SequencedUpFrame
    this.#unacked.push(f)
    if (this.#unacked.length > this.#opts.maxBuffer) {
      this.#opts.onOverflow()
      return
    }
    if (this.#ready) this.#socket!.send(JSON.stringify(f))
  }

  #connect(): void {
    if (this.#stopped) return
    let socket: Socket
    try {
      socket = this.#opts.dial(this.#opts.url, this.#opts.token)
    } catch (err) {
      this.#opts.log(`dial: ${String(err)}`)
      this.#retry()
      return
    }
    this.#socket = socket
    socket.onopen = () => socket.send(JSON.stringify(this.#opts.hello()))
    socket.onmessage = (ev) => this.#receive(socket, ev.data)
    socket.onerror = () => {}
    socket.onclose = () => {
      if (this.#socket !== socket) return
      if (this.#ready) this.#opts.log('lost the controller; redialling')
      this.#socket = null
      this.#ready = false
      this.#retry()
    }
  }

  #retry(): void {
    if (this.#stopped) return
    const delay = this.#backoff * (0.5 + Math.random() / 2)
    this.#backoff = Math.min(this.#backoff * 2, this.#opts.maxBackoffMs)
    this.#timer = setTimeout(() => this.#connect(), delay)
  }

  #receive(socket: Socket, data: unknown): void {
    let frame: DownFrame
    try {
      frame = parseDown(String(data))
    } catch (err) {
      this.#opts.log(`dropped a frame: ${String(err)}`)
      return
    }
    switch (frame.type) {
      case 'welcome':
        this.#drop(frame.acked)
        for (const f of this.#unacked) socket.send(JSON.stringify(f))
        this.#ready = true
        this.#backoff = this.#opts.minBackoffMs
        return
      case 'ack':
        this.#drop(frame.seq)
        return
      default:
        this.#opts.onFrame(frame)
    }
  }

  #drop(acked: number): void {
    const i = this.#unacked.findIndex((f) => f.seq > acked)
    this.#unacked = i < 0 ? [] : this.#unacked.slice(i)
  }
}
