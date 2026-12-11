import { useEffect, useState } from 'react'
import { Bot, ChevronRight, CircleAlert, FileText, LoaderCircle } from 'lucide-react'
import { attachmentUrl, isImage, type Attachment } from '@/lib/api'
import type { Item, Usage } from '@/lib/transcript'
import { HandoffCard } from './HandoffCard'
import { SecretCard } from './SecretCard'
import { PermissionCard } from './PermissionCard'
import { PlanCard } from './PlanCard'
import { Prose } from './Prose'
import { QuestionCard } from './QuestionCard'
import { ResumeNotice } from './ResumeNotice'
import { elapsed, group, summary, type ToolItem } from './steps'
import { ToolCard } from './ToolCard'

export function MessageList({
  threadId,
  items,
  streaming,
  working,
  usage,
}: {
  threadId: number
  items: Item[]
  /** For the plan card's offer of a fresh session. */
  usage?: Usage
  streaming: string
  /** While a turn runs: what the agent is doing, and since when. */
  working?: { activity: string; since?: string }
}) {
  return (
    <ol className="mx-auto flex max-w-3xl flex-col gap-2.5 p-3 md:p-6" aria-label="Transcript">
      {group(items.filter(shown)).map((entry) =>
        entry.kind === 'steps' ? (
          <li key={`steps${entry.tools[0].id}`}>
            <Steps tools={entry.tools} />
          </li>
        ) : (
          <li key={key(entry)} className={entry.kind === 'user' ? 'mt-5 first:mt-0' : undefined}>
            <Entry threadId={threadId} item={entry} usage={usage} />
          </li>
        ),
      )}
      {streaming && (
        <li aria-live="polite">
          <Prose text={streaming} />
        </li>
      )}
      {working && (
        <li>
          <Working activity={working.activity} since={working.since} />
        </li>
      )}
    </ol>
  )
}

/** A folded run of tool calls: one line naming the latest, opening to each
 * call's card. A failed call keeps the run open, so it is seen. */
function Steps({ tools }: { tools: ToolItem[] }) {
  const failed = tools.some((t) => t.result?.isError)
  const last = tools[tools.length - 1]
  const running = !last.result
  return (
    <details className="group/steps" open={failed || undefined}>
      <summary className="flex cursor-pointer list-none items-center gap-2 rounded-md px-1 py-1 text-sm text-muted-foreground select-none hover:text-foreground">
        <ChevronRight
          className="size-4 shrink-0 transition-transform group-open/steps:rotate-90"
          aria-hidden
        />
        <span className="shrink-0">
          {running ? `Running step ${tools.length}` : `Ran ${tools.length} steps`}
        </span>
        <span className="min-w-0 flex-1 truncate text-muted-foreground/70">
          {summary(last.name, last.input) || last.name}
        </span>
        {running && <LoaderCircle className="size-4 shrink-0 animate-spin" aria-label="Running" />}
        {failed && (
          <CircleAlert className="size-4 shrink-0 text-destructive" aria-label="A step failed" />
        )}
      </summary>
      <ol className="mt-2 flex flex-col gap-2 border-l pl-3">
        {tools.map((t) => (
          <li key={t.id}>
            <ToolCard name={t.name} input={t.input} result={t.result} />
          </li>
        ))}
      </ol>
    </details>
  )
}

/** The end of the transcript while a turn runs: a pulse, what the agent is
 * doing, and for how long. */
function Working({ activity, since }: { activity: string; since?: string }) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const tick = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(tick)
  }, [])
  const start = since ? Date.parse(since) : NaN
  // Amber only when the agent is waiting on the user; plain work is neutral.
  const dot = activity === 'Waiting for you' ? 'bg-attention' : 'bg-foreground/40'
  const secs = Number.isNaN(start) ? null : Math.max(0, Math.floor((now - start) / 1000))
  return (
    <p
      role="status"
      className="flex items-center gap-2 px-1 text-sm text-muted-foreground"
      aria-label={`Working: ${activity}`}
    >
      <span className="relative flex size-2.5" aria-hidden>
        <span
          className={`absolute inline-flex size-full animate-ping rounded-full opacity-60 ${dot}`}
        />
        <span className={`relative inline-flex size-2.5 rounded-full ${dot}`} />
      </span>
      <span className="text-foreground">{activity}</span>
      {secs !== null && <span className="tabular-nums">{elapsed(secs)}</span>}
    </p>
  )
}

/** The handoff tool's own call is left out: its HandoffCard says it all. */
const handoffTool = 'mcp__agent-hub__request_user_action'

/** request_secret's call is left out once it raised a card, which says it
 * all; a refused call stays, so the user sees why no card came. */
const secretTool = 'mcp__agent-hub__request_secret'

function shown(item: Item): boolean {
  if (item.kind !== 'tool') return true
  if (item.name === handoffTool) return false
  return !(item.name === secretTool && item.result && !item.result.isError)
}

function key(item: Item): string {
  switch (item.kind) {
    case 'user':
      return `u${item.id}`
    case 'text':
    case 'notice':
      return `${item.kind}${item.key}`
    case 'session':
      return `s${item.key}`
    case 'resume':
      return `r${item.key}`
    case 'turn':
    case 'turn_end':
      return `${item.kind}${item.id}`
    case 'tool':
    case 'permission':
    case 'handoff':
    case 'secret':
      return `${item.kind}${item.id}`
  }
}

function Entry({ threadId, item, usage }: { threadId: number; item: Item; usage?: Usage }) {
  switch (item.kind) {
    case 'user':
      return (
        <div className="ml-auto w-fit max-w-[85%] rounded-2xl bg-muted px-4 py-2.5 text-base md:text-[15px]">
          {item.attachments.length > 0 && (
            <Attachments threadId={threadId} attachments={item.attachments} />
          )}
          {item.text && <p className="whitespace-pre-wrap break-words">{item.text}</p>}
          {item.state === 'queued' && <p className="mt-1 text-xs opacity-75">Queued</p>}
          {item.state === 'failed' && (
            <p className="mt-1 text-xs">Not delivered{item.reason ? `: ${item.reason}` : ''}</p>
          )}
        </div>
      )
    case 'text':
      return <Prose text={item.text} />
    case 'tool':
      if (item.result?.images?.length) return <Screenshots item={item} />
      return <ToolCard name={item.name} input={item.input} result={item.result} />
    case 'permission':
      switch (item.toolName) {
        case 'ExitPlanMode':
          return <PlanCard threadId={threadId} item={item} usage={usage} />
        case 'AskUserQuestion':
          return <QuestionCard threadId={threadId} item={item} />
        default:
          return <PermissionCard threadId={threadId} item={item} />
      }
    case 'handoff':
      return <HandoffCard threadId={threadId} item={item} />
    case 'secret':
      return <SecretCard threadId={threadId} item={item} />
    case 'turn':
      return (
        <p className="flex items-center gap-2 text-xs text-muted-foreground">
          <Bot className="size-4" aria-hidden />
          The agent started this turn on its own.
        </p>
      )
    case 'turn_end':
      return (
        <Notice error={item.status === 'failed'}>
          {item.status === 'interrupted'
            ? 'Interrupted.'
            : item.reason === 'rate_limit_error'
              ? 'Usage limit reached.'
              : `The turn failed${item.reason ? `: ${item.reason}` : '.'}`}
        </Notice>
      )
    case 'resume':
      return <ResumeNotice threadId={threadId} item={item} />
    case 'session':
      if (item.state === 'new') {
        return (
          <div
            role="separator"
            aria-label="New session"
            className="my-3 flex items-center gap-3 text-xs text-muted-foreground"
          >
            <span className="h-px flex-1 bg-border" />
            New session
            <span className="h-px flex-1 bg-border" />
          </div>
        )
      }
      return (
        <Notice error={item.state === 'crashed'}>
          {item.state === 'crashed' ? 'The session crashed' : 'The session stopped'}
          {item.reason ? `: ${item.reason}` : '.'} The next message starts a new one.
        </Notice>
      )
    case 'notice':
      return <Notice error={item.error}>{item.text}</Notice>
  }
}

function Notice({ error, children }: { error?: boolean; children: React.ReactNode }) {
  return (
    <p
      className={`flex items-start gap-2 text-xs ${error ? 'text-destructive' : 'text-muted-foreground'}`}
    >
      {error && <CircleAlert className="mt-px size-4 shrink-0" aria-hidden />}
      <span>{children}</span>
    </p>
  )
}

/** attach_screenshot's images, from the tool result itself. */
function Screenshots({ item }: { item: ToolItem }) {
  const path = typeof item.input.path === 'string' ? item.input.path : 'Screenshot'
  return (
    <figure className="flex flex-col gap-1">
      {item.result!.images!.map((img, i) => (
        <img
          key={i}
          src={`data:${img.mediaType};base64,${img.data}`}
          alt={path}
          loading="lazy"
          className="max-h-96 w-fit max-w-full rounded border object-contain"
        />
      ))}
      <figcaption className="text-xs text-muted-foreground">{path}</figcaption>
    </figure>
  )
}

/** A message's files: images as thumbnails, others as links that download. */
function Attachments({ threadId, attachments }: { threadId: number; attachments: Attachment[] }) {
  return (
    <ul aria-label="Attachments" className="mb-2 flex flex-wrap gap-2 last:mb-0">
      {attachments.map((a) => (
        <li key={a.id}>
          <a
            href={attachmentUrl(threadId, a.id)}
            target="_blank"
            rel="noreferrer"
            className="flex items-center gap-1.5 rounded text-xs underline-offset-2 hover:underline"
          >
            {isImage(a.mediaType) ? (
              <img
                src={attachmentUrl(threadId, a.id)}
                alt={a.name}
                loading="lazy"
                className="max-h-32 max-w-48 rounded object-cover"
              />
            ) : (
              <>
                <FileText className="size-4 shrink-0" aria-hidden />
                <span className="max-w-48 truncate">{a.name}</span>
              </>
            )}
          </a>
        </li>
      ))}
    </ul>
  )
}
