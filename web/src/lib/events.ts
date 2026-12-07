// A thread's event stream, folded into a transcript. EventSource reconnects on
// its own and sends Last-Event-ID, so the server replays exactly what was
// missed. When it gives up (an error status, say), this reopens it after a
// pause, resuming after the last event seen.
import { useEffect, useReducer, useRef, useState } from 'react'
import { emptyTranscript, reduce, type StoredEvent, type Transcript } from './transcript'

const RETRY_MS = 5000

export function useThreadEvents(threadId: number): { transcript: Transcript; connected: boolean } {
  const [transcript, dispatch] = useReducer(reduce, emptyTranscript)
  const [connected, setConnected] = useState(false)
  const lastSeq = useRef(0)
  useEffect(() => {
    lastSeq.current = transcript.lastSeq
  }, [transcript.lastSeq])

  useEffect(() => {
    let source: EventSource | null = null
    let retry: ReturnType<typeof setTimeout> | undefined
    let stopped = false

    const open = () => {
      const after = lastSeq.current
      source = new EventSource(
        `/api/threads/${threadId}/events${after > 0 ? `?after=${after}` : ''}`,
      )
      source.onopen = () => setConnected(true)
      source.addEventListener('event', (e) => {
        dispatch({
          type: 'event',
          event: JSON.parse((e as MessageEvent<string>).data) as StoredEvent,
        })
      })
      source.addEventListener('delta', (e) => {
        dispatch({ type: 'delta', message: JSON.parse((e as MessageEvent<string>).data) })
      })
      source.onerror = () => {
        setConnected(false)
        if (source?.readyState === EventSource.CLOSED && !stopped) {
          retry = setTimeout(open, RETRY_MS)
        }
      }
    }
    open()
    return () => {
      stopped = true
      clearTimeout(retry)
      source?.close()
    }
  }, [threadId])

  return { transcript, connected }
}
