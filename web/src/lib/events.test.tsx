import { act, render, screen } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { useThreadEvents } from './events'

/** Enough of EventSource to drive the hook. */
class FakeEventSource {
  static CLOSED = 2
  static all: FakeEventSource[] = []
  readyState = 1
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  listeners = new Map<string, (e: MessageEvent<string>) => void>()
  closed = false

  readonly url: string

  constructor(url: string) {
    this.url = url
    FakeEventSource.all.push(this)
  }

  addEventListener(type: string, fn: (e: MessageEvent<string>) => void) {
    this.listeners.set(type, fn)
  }

  emit(type: string, data: unknown) {
    act(() => this.listeners.get(type)?.({ data: JSON.stringify(data) } as MessageEvent<string>))
  }

  close() {
    this.closed = true
  }
}

function Probe() {
  const { transcript, connected } = useThreadEvents(9)
  return (
    <p>
      {connected ? 'connected' : 'offline'} seq={transcript.lastSeq} streaming=
      {transcript.streaming}
    </p>
  )
}

beforeEach(() => {
  FakeEventSource.all = []
  vi.stubGlobal('EventSource', FakeEventSource)
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe('useThreadEvents', () => {
  it('folds events and deltas, and resumes after the last seq when it reopens', () => {
    const { unmount } = render(<Probe />)
    const first = FakeEventSource.all[0]
    expect(first.url).toBe('/api/threads/9/events')
    act(() => first.onopen?.())

    first.emit('event', { seq: 1, kind: 'turn_started', payload: { id: 1, startedBy: 'user' } })
    first.emit('event', { seq: 2, kind: 'agent_state', payload: { turn: 'running', tasks: [] } })
    first.emit('delta', {
      event: { type: 'content_block_delta', delta: { type: 'text_delta', text: 'Hi' } },
    })
    expect(screen.getByText('connected seq=2 streaming=Hi')).toBeTruthy()

    // EventSource gave up (an error status): reopen later, after seq 2.
    first.readyState = FakeEventSource.CLOSED
    act(() => first.onerror?.())
    expect(screen.getByText(/^offline/)).toBeTruthy()
    act(() => vi.advanceTimersByTime(5000))
    expect(FakeEventSource.all[1].url).toBe('/api/threads/9/events?after=2')

    unmount()
    expect(FakeEventSource.all[1].closed).toBe(true)
  })
})
