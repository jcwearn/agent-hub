import { useState } from 'react'
import { Clock } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { dontResume, resumeNow } from '@/lib/api'
import type { Item } from '@/lib/transcript'

const timeOf = (iso: string) =>
  new Date(iso).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })

/**
 * The thread stopped on a usage limit and will carry on by itself. The
 * controller sends the message at the time shown; the buttons run it now or
 * drop it. The notice goes when the next turn starts or the resume is
 * cancelled.
 */
export function ResumeNotice({
  threadId,
  item,
}: {
  threadId: number
  item: Extract<Item, { kind: 'resume' }>
}) {
  const [sending, setSending] = useState(false)
  const [error, setError] = useState('')
  const act = async (fn: (id: number) => Promise<void>) => {
    setSending(true)
    setError('')
    try {
      await fn(threadId)
    } catch (e) {
      setError(e instanceof Error ? e.message : String(e))
      setSending(false)
    }
  }
  return (
    <div role="status" className="rounded-lg border px-3 py-2.5 text-sm">
      <p className="flex items-center gap-2">
        <Clock className="size-4 shrink-0 text-muted-foreground" aria-hidden />
        <span>
          Resumes automatically at {item.known ? '' : 'about '}
          {timeOf(item.at)}
          {item.attempt > 1 && (
            <span className="text-muted-foreground"> (attempt {item.attempt})</span>
          )}
        </span>
      </p>
      <div className="mt-2 flex gap-2 pl-6">
        <Button size="sm" variant="secondary" disabled={sending} onClick={() => act(resumeNow)}>
          Resume now
        </Button>
        <Button size="sm" variant="ghost" disabled={sending} onClick={() => act(dontResume)}>
          Don&apos;t resume
        </Button>
      </div>
      {error && <p className="mt-2 pl-6 text-xs text-destructive">{error}</p>}
    </div>
  )
}
