import { useState, type KeyboardEvent } from 'react'
import { SendHorizontal, Square } from 'lucide-react'
import { Button } from '@/components/ui/button'

/** Touch keyboards have no Shift+Enter, so there Enter is a newline and the
 * button sends. */
const touch = () =>
  typeof window.matchMedia === 'function' && window.matchMedia('(pointer: coarse)').matches

/**
 * The message box. While the agent works, a message is queued for it (the
 * SDK takes it at its next chance), or sent after interrupting the turn.
 */
export function Composer({
  busy,
  planOpen = false,
  onSend,
  onInterrupt,
}: {
  /** A turn is running. */
  busy: boolean
  /** A plan waits for approval: what is sent is feedback on it. */
  planOpen?: boolean
  onSend: (text: string) => Promise<void>
  onInterrupt: () => Promise<void>
}) {
  const [text, setText] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const ready = text.trim() !== '' && !sending

  const run = async (interruptFirst: boolean) => {
    if (!ready) return
    setSending(true)
    setError(null)
    try {
      if (interruptFirst) await onInterrupt()
      await onSend(text)
      setText('')
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setSending(false)
    }
  }

  const stop = async () => {
    setError(null)
    try {
      await onInterrupt()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing && !touch()) {
      e.preventDefault()
      void run(false)
    }
  }

  return (
    <div className="border-t bg-background p-3 md:px-6">
      {error && (
        <p role="alert" className="mb-2 text-sm text-destructive">
          {error}
        </p>
      )}
      <textarea
        aria-label="Message"
        className="block max-h-60 min-h-20 w-full resize-y rounded-md border border-input bg-background px-3 py-2 text-base focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none md:text-sm"
        placeholder={
          planOpen
            ? 'Reply to keep planning…'
            : busy
              ? 'Queue a message for the agent…'
              : 'Message the agent…'
        }
        value={text}
        onChange={(e) => setText(e.target.value)}
        onKeyDown={onKeyDown}
      />
      <div className="mt-2 flex flex-wrap items-center justify-end gap-2">
        {busy && (
          <Button variant="outline" size="sm" onClick={stop} className="mr-auto">
            <Square />
            Interrupt
          </Button>
        )}
        {busy && !planOpen && (
          <Button variant="secondary" size="sm" disabled={!ready} onClick={() => run(true)}>
            Interrupt and send
          </Button>
        )}
        <Button size="sm" disabled={!ready} onClick={() => run(false)}>
          <SendHorizontal />
          {planOpen ? 'Keep planning' : busy ? 'Queue' : 'Send'}
        </Button>
      </div>
    </div>
  )
}
