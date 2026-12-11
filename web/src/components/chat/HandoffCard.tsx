import { useState } from 'react'
import { Check, Copy, GitMerge, Hand } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { answerHandoff, type HandoffBody } from '@/lib/api'
import type { HandoffResponse, Item } from '@/lib/transcript'
import { CardFrame, Decided, Footer } from './PermissionCard'

type Handoff = Extract<Item, { kind: 'handoff' }>

const answered: Record<HandoffResponse, string> = {
  done: 'Done',
  output: 'Done, with output',
  declined: 'Declined',
}

/** A step the agent asked the user to take. It does not hold up the agent:
 * the answer is sent to it as a message, and comes back on the event stream,
 * which is what closes the card. */
export function HandoffCard({ threadId, item }: { threadId: number; item: Handoff }) {
  if (item.cardKind === 'merge') return <MergeCard threadId={threadId} item={item} />
  return <ActionCard threadId={threadId} item={item} />
}

/** A link to the pull request when the agent gave a GitHub URL: anything
 * else is shown as text, not followed. */
function prLink(why: string): string | null {
  return /^https:\/\/github\.com\/[\w.-]+\/[\w.-]+\/pull\/\d+$/.test(why) ? why : null
}

/** An await_merge card: Merged sends nothing until agent-hub sees the pull
 * request merged on GitHub; a refusal shows here and the card stays open. */
function MergeCard({ threadId, item }: { threadId: number; item: Handoff }) {
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [writing, setWriting] = useState(false)
  const [text, setText] = useState('')
  const open = !item.answer
  const link = prLink(item.why)
  const decided = item.answer?.response === 'declined' ? 'Not yet' : 'Merged'

  const answer = async (body: HandoffBody) => {
    setSending(true)
    setError(null)
    try {
      await answerHandoff(threadId, item.id, body)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
    setSending(false)
  }

  return (
    <CardFrame
      label={`Merge: ${item.title}`}
      open={open}
      done={
        item.answer && (
          <>
            <GitMerge className="size-4 shrink-0" aria-hidden />
            <span className="truncate">
              {decided}: {item.branch}
            </span>
          </>
        )
      }
    >
      <div className="flex items-center gap-2 font-medium">
        <GitMerge className="size-4 shrink-0" aria-hidden />
        {item.title}
      </div>
      <p className="mt-1 break-words text-muted-foreground">
        {link ? (
          <a href={link} target="_blank" rel="noreferrer" className="underline">
            {link}
          </a>
        ) : (
          item.why
        )}
      </p>
      {open && !writing && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button size="sm" disabled={sending} onClick={() => void answer({ response: 'done' })}>
            Merged
          </Button>
          <Button size="sm" variant="outline" disabled={sending} onClick={() => setWriting(true)}>
            Not yet
          </Button>
        </div>
      )}
      {open && writing && (
        <div className="mt-3">
          <textarea
            aria-label="Reason"
            className="block min-h-20 w-full rounded-md border border-input bg-background px-3 py-2 text-base md:text-sm"
            placeholder="What should change first? (optional)"
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          <div className="mt-2 flex gap-2">
            <Button
              size="sm"
              disabled={sending}
              onClick={() => void answer({ response: 'declined', text: text.trim() || undefined })}
            >
              Send
            </Button>
            <Button size="sm" variant="ghost" disabled={sending} onClick={() => setWriting(false)}>
              Back
            </Button>
          </div>
        </div>
      )}
      {item.answer && (
        <Decided>
          {decided}
          {item.answer.by && ` by ${item.answer.by}`}
          {item.answer.response === 'declined' && item.answer.text && `: ${item.answer.text}`}
        </Decided>
      )}
      <Footer error={error} />
    </CardFrame>
  )
}

function ActionCard({ threadId, item }: { threadId: number; item: Handoff }) {
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [writing, setWriting] = useState<'output' | 'declined' | null>(null)
  const [text, setText] = useState('')
  const [copied, setCopied] = useState(false)
  const open = !item.answer
  const script = [
    ...(item.branch ? [`git fetch && git switch ${item.branch}`] : []),
    ...item.commands,
  ].join('\n')

  const answer = async (body: HandoffBody) => {
    setSending(true)
    setError(null)
    try {
      await answerHandoff(threadId, item.id, body)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
      setSending(false)
    }
  }
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(script)
      setCopied(true)
      setTimeout(() => setCopied(false), 2000)
    } catch {
      setError('Could not copy; select the commands instead.')
    }
  }

  return (
    <CardFrame
      label={`Handoff: ${item.title}`}
      open={open}
      done={
        item.answer && (
          <>
            <Hand className="size-4 shrink-0" aria-hidden />
            <span className="truncate">
              {answered[item.answer.response]}: {item.title}
            </span>
          </>
        )
      }
    >
      <div className="flex items-center gap-2 font-medium">
        <Hand className="size-4 shrink-0" aria-hidden />
        {item.title}
      </div>
      <p className="mt-1 whitespace-pre-wrap break-words text-muted-foreground">{item.why}</p>
      {script && (
        <div className="relative mt-2">
          <pre className="max-h-60 overflow-auto rounded bg-muted/50 p-2 pr-10 font-mono text-xs whitespace-pre-wrap break-words">
            {script}
          </pre>
          <Button
            size="icon"
            variant="ghost"
            className="absolute top-1 right-1 size-7"
            aria-label={copied ? 'Copied' : 'Copy commands'}
            onClick={() => void copy()}
          >
            {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
          </Button>
        </div>
      )}
      <p className="mt-2 text-xs">
        <span className="text-muted-foreground">Expected: </span>
        <span className="whitespace-pre-wrap break-words">{item.expected}</span>
      </p>
      {open && writing === null && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button size="sm" disabled={sending} onClick={() => void answer({ response: 'done' })}>
            Done
          </Button>
          <Button
            size="sm"
            variant="secondary"
            disabled={sending}
            onClick={() => setWriting('output')}
          >
            Done, with output
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={sending}
            onClick={() => setWriting('declined')}
          >
            Decline
          </Button>
        </div>
      )}
      {open && writing !== null && (
        <div className="mt-3">
          <textarea
            aria-label={writing === 'output' ? 'Output' : 'Reason'}
            className="block min-h-24 w-full rounded-md border border-input bg-background px-3 py-2 font-mono text-base md:text-sm"
            placeholder={
              writing === 'output' ? 'Paste what the commands printed' : 'Why not? (optional)'
            }
            value={text}
            onChange={(e) => setText(e.target.value)}
          />
          <div className="mt-2 flex gap-2">
            <Button
              size="sm"
              disabled={sending || (writing === 'output' && !text.trim())}
              onClick={() => void answer({ response: writing, text: text.trim() || undefined })}
            >
              {writing === 'output' ? 'Send output' : 'Decline'}
            </Button>
            <Button size="sm" variant="ghost" disabled={sending} onClick={() => setWriting(null)}>
              Back
            </Button>
          </div>
        </div>
      )}
      {item.answer && (
        <Decided>
          {answered[item.answer.response]}
          {item.answer.by && ` by ${item.answer.by}`}
          {item.answer.response === 'declined' && item.answer.text && `: ${item.answer.text}`}
        </Decided>
      )}
      <Footer error={error} />
    </CardFrame>
  )
}
