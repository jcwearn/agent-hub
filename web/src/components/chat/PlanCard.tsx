import { useState } from 'react'
import { ClipboardList } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { CardFrame, Decided, Footer, type Permission } from './PermissionCard'
import { Prose } from './Prose'
import { planText } from './cards'
import { useDecision } from './decision'

/** Plan approval, as in Claude Code: approve (staying in the default mode,
 * where edits ask), approve and auto-accept edits, or keep planning with
 * feedback. A reply typed in the composer while this is open counts as
 * keep planning too (ChatView). */
export function PlanCard({ threadId, item }: { threadId: number; item: Permission }) {
  const { sending, error, decide } = useDecision(threadId, item.id)
  const [feedback, setFeedback] = useState<string | null>(null)
  const open = !item.decision && !item.expired
  const d = item.decision

  return (
    <CardFrame label="Plan for approval" open={open}>
      <div className="flex items-center gap-2 font-medium">
        <ClipboardList className="size-4 shrink-0" aria-hidden />
        {open ? 'Ready to code?' : 'Plan'}
      </div>
      <div className="mt-2 max-h-[60vh] overflow-auto rounded bg-muted/30 p-3">
        <Prose text={planText(item.input)} />
      </div>
      {open && feedback === null && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button
            size="sm"
            disabled={sending}
            onClick={() => decide({ allow: true, mode: 'acceptEdits' })}
          >
            Approve and auto-accept edits
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={sending}
            onClick={() => decide({ allow: true, mode: 'default' })}
          >
            Approve
          </Button>
          <Button size="sm" variant="outline" disabled={sending} onClick={() => setFeedback('')}>
            Keep planning
          </Button>
        </div>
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
      {d && (
        <Decided>
          {d.allow
            ? d.mode === 'acceptEdits'
              ? 'Approved, auto-accepting edits'
              : 'Approved'
            : `Kept planning${d.message ? `: ${d.message}` : ''}`}
          {d.by && ` (${d.by})`}
        </Decided>
      )}
      <Footer expired={item.expired} error={error} />
    </CardFrame>
  )
}
