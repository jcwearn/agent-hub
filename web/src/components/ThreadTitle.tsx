import { useState, type FormEvent, type KeyboardEvent } from 'react'
import { Check, Pencil, X } from 'lucide-react'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { MAX_TITLE_LENGTH } from '@/lib/api'

interface ThreadTitleProps {
  title: string
  onRename: (title: string) => Promise<void>
}

// The thread's title, editable in place: Enter or the tick saves, Escape or
// the cross cancels. A failed save keeps the editor open with the error.
export function ThreadTitle({ title, onRename }: ThreadTitleProps) {
  const [draft, setDraft] = useState<string | null>(null)
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const cancel = () => {
    setDraft(null)
    setError(null)
  }

  const save = async (e?: FormEvent) => {
    e?.preventDefault()
    if (draft === null) return
    const next = draft.trim()
    if (next === '') {
      setError('A title cannot be blank.')
      return
    }
    if (next === title) {
      cancel()
      return
    }
    setSaving(true)
    try {
      await onRename(next)
      cancel()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setSaving(false)
    }
  }

  const onKeyDown = (e: KeyboardEvent) => {
    if (e.key === 'Escape') cancel()
  }

  if (draft === null) {
    return (
      <div className="group/title flex min-w-0 items-center gap-1">
        {/* The title itself opens the editor on a tap or click; the pencil is
            the keyboard's way in, and shows on hover where there is one. */}
        <h1
          className="-mx-1 cursor-text truncate rounded-md px-1 py-1 text-base font-semibold hover:bg-accent"
          onClick={() => setDraft(title)}
        >
          {title}
        </h1>
        <Button
          variant="ghost"
          size="icon"
          className="size-8 shrink-0 opacity-0 group-hover/title:opacity-100 focus-visible:opacity-100"
          aria-label="Rename thread"
          onClick={() => setDraft(title)}
        >
          <Pencil />
        </Button>
      </div>
    )
  }

  return (
    <form onSubmit={save} className="flex min-w-0 flex-1 flex-col gap-1">
      <div className="flex items-center gap-1">
        <Input
          autoFocus
          aria-label="Thread title"
          value={draft}
          maxLength={MAX_TITLE_LENGTH}
          disabled={saving}
          onChange={(e) => setDraft(e.target.value)}
          onKeyDown={onKeyDown}
          className="h-9"
        />
        <Button
          type="submit"
          variant="ghost"
          size="icon"
          className="h-9 w-9 shrink-0"
          aria-label="Save title"
          disabled={saving}
        >
          <Check />
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="icon"
          className="h-9 w-9 shrink-0"
          aria-label="Cancel rename"
          onClick={cancel}
          disabled={saving}
        >
          <X />
        </Button>
      </div>
      {error && (
        <p role="alert" className="text-xs text-destructive">
          {error}
        </p>
      )}
    </form>
  )
}
