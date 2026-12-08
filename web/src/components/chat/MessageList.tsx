import { Bot, CircleAlert, FileText } from 'lucide-react'
import { attachmentUrl, isImage, type Attachment } from '@/lib/api'
import type { Item } from '@/lib/transcript'
import { HandoffCard } from './HandoffCard'
import { PermissionCard } from './PermissionCard'
import { PlanCard } from './PlanCard'
import { Prose } from './Prose'
import { QuestionCard } from './QuestionCard'
import { ToolCard } from './ToolCard'

export function MessageList({
  threadId,
  items,
  streaming,
}: {
  threadId: number
  items: Item[]
  streaming: string
}) {
  return (
    <ol className="mx-auto flex max-w-3xl flex-col gap-3 p-3 md:p-6" aria-label="Transcript">
      {items.filter(shown).map((item) => (
        <li key={key(item)}>
          <Entry threadId={threadId} item={item} />
        </li>
      ))}
      {streaming && (
        <li aria-live="polite">
          <Prose text={streaming} />
        </li>
      )}
    </ol>
  )
}

/** The handoff tool's own call is left out: its HandoffCard says it all. */
const handoffTool = 'mcp__agent-hub__request_user_action'

function shown(item: Item): boolean {
  return !(item.kind === 'tool' && item.name === handoffTool)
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
    case 'turn':
    case 'turn_end':
      return `${item.kind}${item.id}`
    case 'tool':
    case 'permission':
    case 'handoff':
      return `${item.kind}${item.id}`
  }
}

function Entry({ threadId, item }: { threadId: number; item: Item }) {
  switch (item.kind) {
    case 'user':
      return (
        <div className="ml-auto w-fit max-w-[85%] rounded-lg bg-primary px-3 py-2 text-sm text-primary-foreground">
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
      return <ToolCard name={item.name} input={item.input} result={item.result} />
    case 'permission':
      switch (item.toolName) {
        case 'ExitPlanMode':
          return <PlanCard threadId={threadId} item={item} />
        case 'AskUserQuestion':
          return <QuestionCard threadId={threadId} item={item} />
        default:
          return <PermissionCard threadId={threadId} item={item} />
      }
    case 'handoff':
      return <HandoffCard threadId={threadId} item={item} />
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
            : `The turn failed${item.reason ? `: ${item.reason}` : '.'}`}
        </Notice>
      )
    case 'session':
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
