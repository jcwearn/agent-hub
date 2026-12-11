import { useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { flushSync } from 'react-dom'
import { ArrowUp, FileText, Loader2, Plus, Square, X } from 'lucide-react'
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

/** The box grows with its text up to this share of the window, then scrolls. */
const MAX_HEIGHT_SHARE = 0.4

/** Where Shift+Tab keeps moving focus back instead of cycling the mode. */
const PAGE_SHORTCUT_EXCLUDED =
  'input, select, textarea, [contenteditable=""], [contenteditable="true"], [role="dialog"], [role="menu"], [role="listbox"]'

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
  footer,
  onUpload,
  onSend,
  onInterrupt,
  onCycleMode,
}: {
  /** A turn is running. */
  busy: boolean
  /** A plan waits for approval: what is sent is feedback on it. */
  planOpen?: boolean
  /** Repos a message can name, by full name. */
  repos?: string[]
  commands?: Command[]
  /** Shown under the box: the thread's model and mode. */
  footer?: React.ReactNode
  /** Uploads a file to send with the next message; without it files cannot
   * be attached. */
  onUpload?: (file: File) => Promise<Attachment>
  onSend: (text: string, attachments: number[]) => Promise<void>
  onInterrupt: () => Promise<void>
  /** Moves the thread to its next permission mode, on Shift+Tab. */
  onCycleMode?: () => Promise<void>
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

  // Shift+Tab anywhere on the page cycles the mode, as in Claude Code, but
  // not where it has work of its own: a field (the message box handles it
  // itself), or an open dialog, menu or list.
  const cycleRef = useRef(onCycleMode)
  useLayoutEffect(() => {
    cycleRef.current = onCycleMode
  })
  useEffect(() => {
    const onKey = async (e: globalThis.KeyboardEvent) => {
      const cycle = cycleRef.current
      if (e.key !== 'Tab' || !e.shiftKey || e.altKey || e.ctrlKey || e.metaKey) return
      if (!cycle || e.defaultPrevented || e.isComposing) return
      const el = e.target instanceof Element ? e.target : null
      if (el?.closest(PAGE_SHORTCUT_EXCLUDED)) return
      e.preventDefault()
      setError(null)
      try {
        await cycle()
      } catch (err) {
        setError(err instanceof Error ? err.message : String(err))
      }
    }
    const listener = (e: globalThis.KeyboardEvent) => void onKey(e)
    window.addEventListener('keydown', listener)
    return () => window.removeEventListener('keydown', listener)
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

  // Grow with the text: measured from the content after every render, as
  // the text changes by typing, completion, sending and pasting alike.
  useLayoutEffect(() => {
    const el = box.current
    if (!el) return
    el.style.height = 'auto'
    const max = Math.round(window.innerHeight * MAX_HEIGHT_SHARE)
    el.style.height = `${Math.min(el.scrollHeight, max)}px`
    el.style.overflowY = el.scrollHeight > max ? 'auto' : 'hidden'
  })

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

  const cycleMode = async (cycle: () => Promise<void>) => {
    setError(null)
    try {
      await cycle()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  const onKeyDown = (e: KeyboardEvent<HTMLTextAreaElement>) => {
    if (e.key === 'Tab' && e.shiftKey && onCycleMode && !e.nativeEvent.isComposing) {
      e.preventDefault()
      void cycleMode(onCycleMode)
      return
    }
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
      className="mx-auto w-full max-w-3xl px-3 pb-2 md:px-6"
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
      <div
        className={cn(
          'rounded-2xl border bg-card shadow-sm focus-within:ring-1 focus-within:ring-ring',
          dragging && 'bg-accent/50 ring-2 ring-ring',
        )}
      >
        {files.length > 0 && (
          <ul aria-label="Attachments" className="flex flex-wrap gap-2 px-3 pt-3">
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
            rows={1}
            className="block min-h-11 w-full resize-none bg-transparent px-4 pt-3 pb-1 text-base focus-visible:outline-none md:text-sm"
            placeholder={
              planOpen
                ? 'Reply to keep planning…'
                : busy
                  ? 'Queue a message…'
                  : 'Message the agent…'
            }
            value={text}
            onChange={(e) => {
              setText(e.target.value)
              setCaret(e.target.selectionStart)
              setActive(0)
            }}
            onSelect={(e) => setCaret(e.currentTarget.selectionStart)}
            onKeyDown={onKeyDown}
            onPaste={(e) => {
              const pasted = [...e.clipboardData.files]
              if (!canAttach || !pasted.length) return
              e.preventDefault()
              attach(pasted)
            }}
          />
        </div>
        <div className="flex items-center gap-1 px-2 pb-2">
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
                size="icon"
                className="size-10 rounded-full md:size-9"
                aria-label="Attach files"
                title="Attach files"
                onClick={() => picker.current?.click()}
              >
                <Plus />
              </Button>
            </>
          )}
          <span className="flex-1" />
          {busy && !planOpen && ready && (
            <Button
              variant="ghost"
              size="sm"
              className="h-9 text-xs"
              title="Stop the turn, then send this"
              onClick={() => run(true)}
            >
              Interrupt and send
            </Button>
          )}
          {busy && (
            <Button
              variant="outline"
              size="icon"
              className="size-10 rounded-full md:size-9"
              aria-label="Interrupt"
              title="Stop the agent"
              onClick={stop}
            >
              <Square className="fill-current" />
            </Button>
          )}
          {(!busy || ready) && (
            <Button
              size="icon"
              className="size-10 rounded-full disabled:border disabled:bg-transparent md:size-9"
              disabled={!ready}
              aria-label={planOpen ? 'Keep planning' : busy ? 'Queue' : 'Send'}
              title={planOpen ? 'Keep planning' : busy ? 'Queue for the agent' : 'Send'}
              onClick={() => run(false)}
            >
              <ArrowUp />
            </Button>
          )}
        </div>
      </div>
      {footer && <div className="mt-1">{footer}</div>}
    </div>
  )
}
