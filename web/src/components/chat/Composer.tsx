import { useRef, useState, type KeyboardEvent } from 'react'
import { flushSync } from 'react-dom'
import { SendHorizontal, Square } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { activeToken, complete, matches, mentionName } from '@/lib/mentions'
import { cn } from '@/lib/utils'

/** A slash command or repo skill the box can complete. */
export interface Command {
  name: string
  description?: string
}

interface Suggestion {
  value: string
  label: string
  detail?: string
}

/** Touch keyboards have no Shift+Enter, so there Enter is a newline and the
 * button sends. */
const touch = () =>
  typeof window.matchMedia === 'function' && window.matchMedia('(pointer: coarse)').matches

/**
 * The message box. While the agent works, a message is queued for it (the
 * SDK takes it at its next chance), or sent after interrupting the turn.
 * @ completes a repo and / (at the start) a command or skill.
 */
export function Composer({
  busy,
  planOpen = false,
  repos = [],
  commands = [],
  onFocusChange,
  onSend,
  onInterrupt,
}: {
  /** A turn is running. */
  busy: boolean
  /** A plan waits for approval: what is sent is feedback on it. */
  planOpen?: boolean
  /** Repos a message can name, by full name. */
  repos?: string[]
  commands?: Command[]
  /** The box gained or lost focus: on a phone, the keyboard is up. */
  onFocusChange?: (focused: boolean) => void
  onSend: (text: string) => Promise<void>
  onInterrupt: () => Promise<void>
}) {
  const [text, setText] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [caret, setCaret] = useState(0)
  const [active, setActive] = useState(0)
  /** The token start the user dismissed suggestions for, with Escape. */
  const [dismissed, setDismissed] = useState<number | null>(null)
  const box = useRef<HTMLTextAreaElement>(null)
  const ready = text.trim() !== '' && !sending

  const token = activeToken(text, caret)
  const suggestions: Suggestion[] =
    !token || token.start === dismissed
      ? []
      : token.trigger === '@'
        ? matches(repos, token.query, (r) =>
            // The name alone, unless the query names the owner.
            token.query.includes('/') ? r : r.slice(r.indexOf('/') + 1),
          ).map((r) => ({
            value: mentionName(r, repos),
            label: `@${mentionName(r, repos)}`,
            detail: r,
          }))
        : matches(commands, token.query, (c) => c.name).map((c) => ({
            value: c.name,
            label: `/${c.name}`,
            detail: c.description,
          }))
  const open = suggestions.length > 0
  const current = Math.min(active, suggestions.length - 1)

  const pick = (s: Suggestion) => {
    if (!token) return
    const done = complete(text, caret, token, s.value)
    // Rendered at once, so the caret can go after the completion.
    flushSync(() => {
      setText(done.text)
      setCaret(done.caret)
      setActive(0)
    })
    box.current?.focus()
    box.current?.setSelectionRange(done.caret, done.caret)
  }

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
    if (open && !e.nativeEvent.isComposing) {
      const move = { ArrowDown: 1, ArrowUp: -1 }[e.key]
      if (move) {
        e.preventDefault()
        setActive((current + move + suggestions.length) % suggestions.length)
        return
      }
      if (e.key === 'Enter' || e.key === 'Tab') {
        e.preventDefault()
        pick(suggestions[current])
        return
      }
      if (e.key === 'Escape') {
        e.preventDefault()
        setDismissed(token!.start)
        return
      }
    }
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
      <div className="relative">
        {open && (
          <ul
            id="composer-suggestions"
            role="listbox"
            aria-label={token!.trigger === '@' ? 'Repos' : 'Commands'}
            className="absolute bottom-full left-0 z-10 mb-1 max-h-64 w-full overflow-y-auto rounded-md border bg-popover p-1 shadow-md md:w-96"
          >
            {suggestions.map((s, i) => (
              <li
                key={s.value}
                id={`composer-suggestion-${i}`}
                role="option"
                aria-selected={i === current}
                // Keep the box focused, so the keyboard stays up on a phone.
                onMouseDown={(e) => e.preventDefault()}
                onClick={() => pick(s)}
                className={cn(
                  'flex cursor-pointer flex-col rounded px-2 py-2 text-sm md:py-1.5',
                  i === current && 'bg-accent text-accent-foreground',
                )}
              >
                <span className="font-mono">{s.label}</span>
                {s.detail && (
                  <span className="truncate text-xs text-muted-foreground">{s.detail}</span>
                )}
              </li>
            ))}
          </ul>
        )}
        <textarea
          ref={box}
          aria-label="Message"
          aria-autocomplete="list"
          aria-controls={open ? 'composer-suggestions' : undefined}
          aria-activedescendant={open ? `composer-suggestion-${current}` : undefined}
          className="block max-h-60 min-h-20 w-full resize-y rounded-md border border-input bg-background px-3 py-2 text-base focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none md:text-sm"
          placeholder={
            planOpen
              ? 'Reply to keep planning…'
              : busy
                ? 'Queue a message for the agent…'
                : 'Message the agent…'
          }
          value={text}
          onChange={(e) => {
            setText(e.target.value)
            setCaret(e.target.selectionStart)
            setActive(0)
          }}
          onSelect={(e) => setCaret(e.currentTarget.selectionStart)}
          onFocus={() => onFocusChange?.(true)}
          onBlur={() => onFocusChange?.(false)}
          onKeyDown={onKeyDown}
        />
      </div>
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
