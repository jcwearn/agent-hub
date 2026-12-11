import { useState } from 'react'
import { ClipboardList } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { decidePermission, newSession, sendMessage, setMode, type Mode } from '@/lib/api'
import type { Usage } from '@/lib/transcript'
import { cn } from '@/lib/utils'
import { CardFrame, Footer, type Permission } from './PermissionCard'
import { Prose } from './Prose'
import { FRESH_AT, FRESH_DENY, freshMessage, isLong, planText } from './cards'
import { useDecision } from './decision'

/** Plan approval, as in Claude Code: approve (staying in the default mode,
 * where edits ask), approve and auto-accept edits, or keep planning with
 * feedback. A reply typed in the composer while this is open counts as
 * keep planning too (ChatView). A checkbox starts the approved work in a
 * fresh session, which begins with the plan; it is ticked by default once the
 * context is FRESH_AT full. */
export function PlanCard({
  threadId,
  item,
  usage,
}: {
  threadId: number
  item: Permission
  usage?: Usage
}) {
  const { sending: deciding, error: decideError, decide } = useDecision(threadId, item.id)
  const [starting, setStarting] = useState(false)
  const [freshError, setFreshError] = useState<string | null>(null)
  const sending = deciding || starting
  const error = decideError ?? freshError
  const full = !!usage?.context && !!usage.window && usage.context / usage.window >= FRESH_AT
  // null follows the context until the box is clicked.
  const [pick, setPick] = useState<boolean | null>(null)
  const fresh = pick ?? full
  const [feedback, setFeedback] = useState<string | null>(null)
  const [all, setAll] = useState(false)
  const open = !item.decision && !item.expired
  const d = item.decision
  const text = planText(item.input)
  const long = isLong(text)
  // End the planning session's turn, leave plan mode, then start over with
  // the plan as the first message.
  const approveFresh = async (mode: Mode) => {
    setStarting(true)
    setFreshError(null)
    try {
      await decidePermission(threadId, item.id, { allow: false, message: FRESH_DENY })
      await setMode(threadId, mode)
      await newSession(threadId)
      await sendMessage(threadId, crypto.randomUUID(), freshMessage(text))
    } catch (err) {
      setFreshError(err instanceof Error ? err.message : String(err))
      setStarting(false)
    }
  }
  const approve = (mode: Mode) => (fresh ? approveFresh(mode) : decide({ allow: true, mode }))
  const done = (
    <>
      <ClipboardList className="size-4 shrink-0" aria-hidden />
      <span className="truncate">
        {d
          ? d.allow
            ? d.mode === 'auto'
              ? 'Plan approved, in auto mode'
              : d.mode === 'acceptEdits'
                ? 'Plan approved, auto-accepting edits'
                : 'Plan approved'
            : d.message === FRESH_DENY
              ? 'Plan approved in a new session'
              : `Kept planning${d.message ? `: ${d.message}` : ''}`
          : 'Plan (no longer waiting)'}
        {d?.by && ` (${d.by})`}
      </span>
    </>
  )

  return (
    <CardFrame label="Plan for approval" open={open} done={done}>
      <div className="flex items-center gap-2 font-medium">
        <ClipboardList className="size-4 shrink-0" aria-hidden />
        {open ? 'Ready to code?' : 'Plan'}
      </div>
      <div
        className={cn(
          'relative mt-2 overflow-hidden rounded bg-muted/30 p-3',
          long && !all && open && 'max-h-64',
        )}
      >
        <Prose text={text} />
        {long && !all && open && (
          <div className="pointer-events-none absolute inset-x-0 bottom-0 h-16 bg-gradient-to-t from-background to-transparent" />
        )}
      </div>
      {long && open && (
        <button
          type="button"
          className="mt-1 text-xs text-muted-foreground underline-offset-2 hover:underline"
          aria-expanded={all}
          onClick={() => setAll(!all)}
        >
          {all ? 'Show less' : 'Show all'}
        </button>
      )}
      {open && feedback === null && (
        <>
          <label className="mt-3 flex w-fit items-center gap-2 text-sm">
            <input
              type="checkbox"
              className="size-4 accent-primary"
              checked={fresh}
              disabled={sending}
              onChange={(e) => setPick(e.target.checked)}
            />
            Start in a fresh session
            {full && (
              <span className="text-xs text-muted-foreground">(context is past half full)</span>
            )}
          </label>
          <div className="mt-2 flex flex-wrap gap-2">
            <Button size="sm" disabled={sending} onClick={() => approve('auto')}>
              Approve in auto mode
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={sending}
              onClick={() => approve('acceptEdits')}
            >
              Approve and auto-accept edits
            </Button>
            <Button
              size="sm"
              variant="secondary"
              disabled={sending}
              onClick={() => approve('default')}
            >
              Approve
            </Button>
            <Button size="sm" variant="outline" disabled={sending} onClick={() => setFeedback('')}>
              Keep planning
            </Button>
          </div>
        </>
      )}
      {open && feedback !== null && (
        <div className="mt-3">
          <textarea
            aria-label="What should change?"
            className="block min-h-16 w-full rounded-md border border-input bg-background px-3 py-2 text-base md:text-sm"
            placeholder="What should change?"
            value={feedback}
            onChange={(e) => setFeedback(e.target.value)}
          />
          <div className="mt-2 flex gap-2">
            <Button
              size="sm"
              disabled={sending}
              onClick={() => decide({ allow: false, message: feedback.trim() || 'Keep planning.' })}
            >
              Send feedback
            </Button>
            <Button size="sm" variant="ghost" disabled={sending} onClick={() => setFeedback(null)}>
              Back
            </Button>
          </div>
        </div>
      )}
      <Footer expired={item.expired} error={error} />
    </CardFrame>
  )
}
