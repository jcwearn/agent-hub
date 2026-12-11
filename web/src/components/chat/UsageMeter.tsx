import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import type { RateLimit, Usage } from '@/lib/transcript'

const windows: { type: string; label: string }[] = [
  { type: 'five_hour', label: '5h' },
  { type: 'seven_day', label: '7d' },
]

const tokens = (n: number) => n.toLocaleString()

/** The header pill: how full the context is and how much of the plan is used,
 * with the details a click away. */
export function UsageMeter({
  usage,
  rateLimits,
}: {
  usage: Usage
  rateLimits: Record<string, RateLimit>
}) {
  const ctx =
    usage.context !== undefined && usage.window
      ? `${Math.round((usage.context / usage.window) * 100)}%`
      : '—'
  const utils = Object.values(rateLimits)
    .map((r) => r.utilization)
    .filter((u): u is number => u !== undefined)
  const plan = utils.length > 0 ? `${Math.round(Math.max(...utils) * 100)}%` : '—'

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          className="h-10 px-2 text-xs text-muted-foreground tabular-nums md:h-9"
          aria-label={`Context ${ctx}, plan ${plan}`}
        >
          ctx {ctx} · plan {plan}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-72">
        <dl
          className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 px-2 py-2 text-xs"
          aria-label="Session usage"
        >
          <dt className="text-muted-foreground">Context</dt>
          <dd className="text-right tabular-nums">
            {usage.context !== undefined ? tokens(usage.context) : '—'}
            {usage.window ? ` / ${tokens(usage.window)}` : ''}
          </dd>
          <dt className="text-muted-foreground">Session cost</dt>
          <dd className="text-right tabular-nums">
            {usage.cost !== undefined ? `$${usage.cost.toFixed(2)}` : '—'}
          </dd>
          <dt className="text-muted-foreground">Cache read</dt>
          <dd className="text-right tabular-nums">{tokens(usage.cacheRead)}</dd>
          <dt className="text-muted-foreground">Cache write</dt>
          <dd className="text-right tabular-nums">{tokens(usage.cacheWrite)}</dd>
        </dl>
        {utils.length > 0 && <DropdownMenuSeparator />}
        <PlanUsage rateLimits={rateLimits} />
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** Plan usage per window, from the latest rate_limit_event, with reset times. */
function PlanUsage({ rateLimits }: { rateLimits: Record<string, RateLimit> }) {
  const shown = windows.filter((w) => rateLimits[w.type]?.utilization !== undefined)
  if (shown.length === 0) return null
  return (
    <div className="space-y-1 px-2 py-2 text-xs" aria-label="Plan usage">
      <p className="text-muted-foreground">Plan usage</p>
      {shown.map((w) => {
        const r = rateLimits[w.type]
        const pct = Math.round((r.utilization ?? 0) * 100)
        const resets = r.resetsAt ? new Date(r.resetsAt).toLocaleString() : undefined
        return (
          <div key={w.type}>
            <span className="flex items-center gap-2">
              <span className="w-6 text-muted-foreground">{w.label}</span>
              <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted" aria-hidden>
                <span
                  className={`block h-full ${r.status === 'allowed' ? 'bg-foreground/60' : 'bg-destructive'}`}
                  style={{ width: `${Math.min(pct, 100)}%` }}
                />
              </span>
              <span className="tabular-nums">{pct}%</span>
            </span>
            {resets && <p className="pl-8 text-muted-foreground">resets {resets}</p>}
          </div>
        )
      })}
    </div>
  )
}
