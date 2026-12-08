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
      <div className="flex min-w-0 items-center gap-1">
        <h1 className="truncate text-base font-semibold">{title}</h1>
        <Button
          variant="ghost"
          size="icon"
          className="size-10 shrink-0 md:size-8"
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
