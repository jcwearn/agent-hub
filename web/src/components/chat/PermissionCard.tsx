import { ShieldQuestion } from 'lucide-react'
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

  return (
    <CardFrame label={`Permission request: ${item.toolName}`} open={open}>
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
      {item.decision && (
        <Decided>
          {item.decision.allow
            ? item.decision.remember
              ? "Allowed, and won't ask again this session"
              : 'Allowed'
            : 'Denied'}
          {item.decision.by && ` by ${item.decision.by}`}
        </Decided>
      )}
      <Footer expired={item.expired} error={error} />
    </CardFrame>
  )
}

/** The frame every permission-style card shares: highlighted while open. */
export function CardFrame({
  label,
  open,
  children,
}: {
  label: string
  open: boolean
  children: React.ReactNode
}) {
  return (
    <section
      aria-label={label}
      className={`rounded-md border p-3 text-sm ${open ? 'border-amber-500/60 bg-amber-500/5' : 'opacity-75'}`}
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
