import { useState } from 'react'
import { decidePermission, type DecisionBody } from '@/lib/api'

/** Answering a permission request. The decision comes back on the event
 * stream, which is what closes a card; until then the card stays disabled,
 * so it cannot be answered twice. A failed POST re-enables it. */
export function useDecision(threadId: number, requestId: string) {
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const decide = async (body: DecisionBody) => {
    setSending(true)
    setError(null)
    try {
      await decidePermission(threadId, requestId, body)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
      setSending(false)
    }
  }
  return { sending, error, decide }
}
