import type { ComponentProps } from 'react'
import Markdown, { type Components } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { Bot, CircleAlert } from 'lucide-react'
import type { Item } from '@/lib/transcript'
import { PermissionCard } from './PermissionCard'
import { ToolCard } from './ToolCard'

/** Model output as GitHub-flavoured markdown. Raw HTML is not rendered, and
 * links open outside the app. */
export function Prose({ text }: { text: string }) {
  return (
    <div className="prose-chat">
      <Markdown remarkPlugins={[remarkGfm]} components={components}>
        {text}
      </Markdown>
    </div>
  )
}

function Link({ node: _node, ...props }: ComponentProps<'a'> & { node?: unknown }) {
  return <a {...props} target="_blank" rel="noopener noreferrer" />
}

const components: Components = { a: Link }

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
      {items.map((item) => (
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
      return `${item.kind}${item.id}`
  }
}

function Entry({ threadId, item }: { threadId: number; item: Item }) {
  switch (item.kind) {
    case 'user':
      return (
        <div className="ml-auto w-fit max-w-[85%] rounded-lg bg-primary px-3 py-2 text-sm text-primary-foreground">
          <p className="whitespace-pre-wrap break-words">{item.text}</p>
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
      return <PermissionCard threadId={threadId} item={item} />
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
