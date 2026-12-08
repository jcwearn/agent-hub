import { useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { flushSync } from 'react-dom'
import { FileText, Loader2, Paperclip, SendHorizontal, Square, X } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { MAX_ATTACHMENT_BYTES, MAX_MESSAGE_ATTACHMENTS, isImage, type Attachment } from '@/lib/api'
import { activeToken, complete, matches, mentionName } from '@/lib/mentions'
import { cn } from '@/lib/utils'

/** A file picked for the next message: uploading, uploaded or refused. */
interface Pending {
  key: number
  name: string
  /** An object URL for an image's thumbnail. */
  preview?: string
  attachment?: Attachment
  error?: string
}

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
  onUpload,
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
  /** Uploads a file to send with the next message; without it files cannot
   * be attached. */
  onUpload?: (file: File) => Promise<Attachment>
  onSend: (text: string, attachments: number[]) => Promise<void>
  onInterrupt: () => Promise<void>
}) {
  const [text, setText] = useState('')
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [caret, setCaret] = useState(0)
  const [active, setActive] = useState(0)
  /** The token start the user dismissed suggestions for, with Escape. */
  const [dismissed, setDismissed] = useState<number | null>(null)
  const [files, setFiles] = useState<Pending[]>([])
  const [dragging, setDragging] = useState(false)
  const box = useRef<HTMLTextAreaElement>(null)
  const picker = useRef<HTMLInputElement>(null)
  const nextKey = useRef(0)
  // Plan feedback is a reply to a card, which carries no files.
  const canAttach = onUpload !== undefined && !planOpen
  const uploaded = files.flatMap((f) => (f.attachment ? [f.attachment.id] : []))
  const uploading = files.some((f) => !f.attachment && !f.error)
  const ready = (text.trim() !== '' || uploaded.length > 0) && !uploading && !sending

  // The thumbnails' object URLs, freed when the composer goes.
  const previews = useRef(new Set<string>())
  useEffect(() => {
    const urls = previews.current
    return () => urls.forEach((u) => URL.revokeObjectURL(u))
  }, [])

  const drop = (key: number) =>
    setFiles((fs) =>
      fs.filter((f) => {
        if (f.key === key && f.preview) {
          URL.revokeObjectURL(f.preview)
          previews.current.delete(f.preview)
        }
        return f.key !== key
      }),
    )

  const attach = (list: Iterable<File>) => {
    if (!onUpload || !canAttach) return
    let room = MAX_MESSAGE_ATTACHMENTS - files.length
    const added: Pending[] = []
    for (const file of list) {
      const p: Pending = { key: nextKey.current++, name: file.name || 'pasted image' }
      if (room <= 0) p.error = `at most ${MAX_MESSAGE_ATTACHMENTS} files a message`
      else if (file.size > MAX_ATTACHMENT_BYTES)
        p.error = `bigger than ${MAX_ATTACHMENT_BYTES >> 20} MB`
      else if (file.size === 0) p.error = 'empty'
      else {
        room--
        if (isImage(file.type) && typeof URL.createObjectURL === 'function') {
          p.preview = URL.createObjectURL(file)
          previews.current.add(p.preview)
        }
        onUpload(file).then(
          (attachment) =>
            setFiles((fs) => fs.map((f) => (f.key === p.key ? { ...f, attachment } : f))),
          (err: unknown) =>
            setFiles((fs) =>
              fs.map((f) =>
                f.key === p.key
                  ? { ...f, error: err instanceof Error ? err.message : String(err) }
                  : f,
              ),
            ),
        )
      }
      added.push(p)
    }
    if (added.length) setFiles((fs) => [...fs, ...added])
  }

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
      await onSend(text, uploaded)
      setText('')
      files.forEach((f) => f.preview && URL.revokeObjectURL(f.preview))
      setFiles([])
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
    <div
      className={cn(
        'border-t bg-background p-3 md:px-6',
        dragging && 'bg-accent/50 ring-2 ring-ring ring-inset',
      )}
      onDragOver={(e) => {
        if (!canAttach || !e.dataTransfer.types.includes('Files')) return
        e.preventDefault()
        setDragging(true)
      }}
      onDragLeave={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false)
      }}
      onDrop={(e) => {
        setDragging(false)
        if (!canAttach || !e.dataTransfer.files.length) return
        e.preventDefault()
        attach(e.dataTransfer.files)
      }}
    >
      {error && (
        <p role="alert" className="mb-2 text-sm text-destructive">
          {error}
        </p>
      )}
      {files.length > 0 && (
        <ul aria-label="Attachments" className="mb-2 flex flex-wrap gap-2">
          {files.map((f) => (
            <li
              key={f.key}
              className={cn(
                'flex max-w-56 items-center gap-2 rounded-md border py-1 pr-1 pl-1 text-xs',
                f.error && 'border-destructive text-destructive',
              )}
            >
              {f.preview ? (
                <img src={f.preview} alt="" className="size-8 shrink-0 rounded object-cover" />
              ) : (
                <FileText className="size-4 shrink-0" aria-hidden />
              )}
              <span className="min-w-0">
                <span className="block truncate">{f.name}</span>
                {f.error && <span className="block truncate">{f.error}</span>}
              </span>
              {!f.attachment && !f.error && (
                <Loader2 className="size-4 shrink-0 animate-spin" aria-label="Uploading" />
              )}
              <Button
                variant="ghost"
                size="icon"
                className="size-6 shrink-0"
                aria-label={`Remove ${f.name}`}
                onClick={() => drop(f.key)}
              >
                <X />
              </Button>
            </li>
          ))}
        </ul>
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
          onPaste={(e) => {
            const pasted = [...e.clipboardData.files]
            if (!canAttach || !pasted.length) return
            e.preventDefault()
            attach(pasted)
          }}
        />
      </div>
      <div className="mt-2 flex flex-wrap items-center justify-end gap-2">
        {canAttach && (
          <>
            <input
              ref={picker}
              type="file"
              multiple
              hidden
              aria-label="Attach files"
              onChange={(e) => {
                attach(e.target.files ?? [])
                e.target.value = ''
              }}
            />
            <Button
              variant="ghost"
              size="sm"
              className={busy ? undefined : 'mr-auto'}
              aria-label="Attach files"
              title="Attach files"
              onClick={() => picker.current?.click()}
            >
              <Paperclip />
            </Button>
          </>
        )}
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
