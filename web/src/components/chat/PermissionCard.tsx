import { useState } from 'react'
import { ShieldQuestion } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { decidePermission } from '@/lib/api'
import type { Item } from '@/lib/transcript'

type Permission = Extract<Item, { kind: 'permission' }>

/** A tool call waiting for the user. The decision comes back on the event
 * stream, which is what closes the card. */
export function PermissionCard({ threadId, item }: { threadId: number; item: Permission }) {
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const open = !item.decision && !item.expired

  const decide = async (allow: boolean) => {
    setSending(true)
    setError(null)
    try {
      await decidePermission(threadId, item.id, allow)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
      setSending(false)
    }
  }

  return (
    <section
      aria-label={`Permission request: ${item.toolName}`}
      className={`rounded-md border p-3 text-sm ${open ? 'border-amber-500/60 bg-amber-500/5' : 'opacity-75'}`}
    >
      <div className="flex items-center gap-2 font-medium">
        <ShieldQuestion className="size-4 shrink-0" aria-hidden />
        {item.title ?? `Allow ${item.toolName}?`}
      </div>
      {item.reason && <p className="mt-1 text-xs text-muted-foreground">{item.reason}</p>}
      <pre className="mt-2 max-h-60 overflow-auto rounded bg-muted/50 p-2 font-mono text-xs whitespace-pre-wrap break-words">
        {typeof item.input.command === 'string'
          ? item.input.command
          : JSON.stringify(item.input, null, 2)}
      </pre>
      {open && (
        <div className="mt-3 flex gap-2">
          <Button size="sm" disabled={sending} onClick={() => decide(true)}>
            Allow
          </Button>
          <Button size="sm" variant="outline" disabled={sending} onClick={() => decide(false)}>
            Deny
          </Button>
        </div>
      )}
      {item.decision && (
        <p className="mt-2 text-xs text-muted-foreground">
          {item.decision.allow ? 'Allowed' : 'Denied'}
          {item.decision.by && ` by ${item.decision.by}`}
        </p>
      )}
      {item.expired && <p className="mt-2 text-xs text-muted-foreground">No longer waiting.</p>}
      {error && (
        <p role="alert" className="mt-2 text-xs text-destructive">
          {error}
        </p>
      )}
    </section>
  )
}
