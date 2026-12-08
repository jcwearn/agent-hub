import { ChevronRight, ShieldQuestion } from 'lucide-react'
import { Button } from '@/components/ui/button'
import type { Item } from '@/lib/transcript'
import { rememberedRules } from './cards'
import { useDecision } from './decision'

export type Permission = Extract<Item, { kind: 'permission' }>

/** A tool call waiting for the user. The decision comes back on the event
 * stream, which is what closes the card. */
export function PermissionCard({ threadId, item }: { threadId: number; item: Permission }) {
  const { sending, error, decide } = useDecision(threadId, item.id)
  const open = !item.decision && !item.expired
  const rules = rememberedRules(item.suggestions)
  const d = item.decision
  const done = (
    <>
      <ShieldQuestion className="size-4 shrink-0" aria-hidden />
      <span className="truncate">
        {d
          ? `${d.allow ? (d.remember ? "Allowed, and won't ask again this session" : 'Allowed') : 'Denied'}: ${item.toolName}${d.by ? ` by ${d.by}` : ''}`
          : `No longer waiting: ${item.toolName}`}
      </span>
    </>
  )

  return (
    <CardFrame label={`Permission request: ${item.toolName}`} open={open} done={done}>
      <div className="flex items-center gap-2 font-medium">
        <ShieldQuestion className="size-4 shrink-0" aria-hidden />
        {item.title ?? `Allow ${item.toolName}?`}
      </div>
      {item.approvals ? (
        <div className="mt-2">
          <p className="text-xs text-muted-foreground">
            Allowing this lets it through on GitHub, once:
          </p>
          <ul aria-label="GitHub actions" className="mt-1 list-disc pl-5">
            {item.approvals.map((a) => (
              <li key={a}>{a}</li>
            ))}
          </ul>
        </div>
      ) : (
        item.reason && <p className="mt-1 text-xs text-muted-foreground">{item.reason}</p>
      )}
      <pre className="mt-2 max-h-60 overflow-auto rounded bg-muted/50 p-2 font-mono text-xs whitespace-pre-wrap break-words">
        {typeof item.input.command === 'string'
          ? item.input.command
          : JSON.stringify(item.input, null, 2)}
      </pre>
      {open && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button size="sm" disabled={sending} onClick={() => decide({ allow: true })}>
            Allow
          </Button>
          {rules.length > 0 && (
            <Button
              size="sm"
              variant="secondary"
              disabled={sending}
              title={`For the rest of this session: ${rules.join(', ')}`}
              onClick={() => decide({ allow: true, remember: true })}
            >
              Allow, don&apos;t ask again
            </Button>
          )}
          <Button
            size="sm"
            variant="outline"
            disabled={sending}
            onClick={() => decide({ allow: false })}
          >
            Deny
          </Button>
        </div>
      )}
      {open && rules.length > 0 && (
        <p className="mt-2 text-xs text-muted-foreground">
          &ldquo;Don&apos;t ask again&rdquo; allows {rules.join(', ')} for the rest of this session.
        </p>
      )}
      <Footer expired={item.expired} error={error} />
    </CardFrame>
  )
}

/** The frame every permission-style card shares: highlighted while open.
 * Given `done` (a decided or expired card), it folds to that one line, which
 * opens to the rest. */
export function CardFrame({
  label,
  open,
  done,
  children,
}: {
  label: string
  open: boolean
  done?: React.ReactNode
  children: React.ReactNode
}) {
  if (done && !open) {
    return (
      <section aria-label={label} className="text-sm">
        <details className="group/done rounded-md border">
          <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 text-muted-foreground select-none hover:text-foreground">
            <ChevronRight
              className="size-4 shrink-0 transition-transform group-open/done:rotate-90"
              aria-hidden
            />
            {done}
          </summary>
          <div className="border-t p-3">{children}</div>
        </details>
      </section>
    )
  }
  return (
    <section
      aria-label={label}
      className={`rounded-md border p-3 text-sm ${open ? 'border-attention/60 bg-attention/5' : 'opacity-75'}`}
    >
      {children}
    </section>
  )
}

export function Decided({ children }: { children: React.ReactNode }) {
  return <p className="mt-2 text-xs text-muted-foreground">{children}</p>
}

export function Footer({ expired, error }: { expired?: boolean; error: string | null }) {
  return (
    <>
      {expired && <p className="mt-2 text-xs text-muted-foreground">No longer waiting.</p>}
      {error && (
        <p role="alert" className="mt-2 text-xs text-destructive">
          {error}
        </p>
      )}
    </>
  )
}
