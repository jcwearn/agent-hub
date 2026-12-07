import {
  CircleAlert,
  FilePen,
  FilePlus,
  FileText,
  LoaderCircle,
  Search,
  Terminal,
  Wrench,
} from 'lucide-react'
import type { ToolResult } from '@/lib/transcript'

type Input = Record<string, unknown>

const str = (v: unknown) => (typeof v === 'string' ? v : '')

/** How many lines of a Read result to show. */
const EXCERPT_LINES = 40

/** One tool call, collapsed to a line until opened. */
export function ToolCard({
  name,
  input,
  result,
}: {
  name: string
  input: Input
  result?: ToolResult
}) {
  const Icon = icons[name] ?? Wrench
  return (
    <details className="group rounded-md border bg-muted/20 text-sm">
      <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2 select-none">
        <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden />
        <span className="font-medium">{name}</span>
        <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">
          {summary(name, input)}
        </span>
        {!result && (
          <LoaderCircle
            className="size-4 shrink-0 animate-spin text-muted-foreground"
            aria-label="Running"
          />
        )}
        {result?.isError && (
          <CircleAlert className="size-4 shrink-0 text-destructive" aria-label="Failed" />
        )}
      </summary>
      <div className="space-y-2 border-t p-3">
        <Body name={name} input={input} result={result} />
      </div>
    </details>
  )
}

const icons: Record<string, typeof Wrench> = {
  Bash: Terminal,
  Read: FileText,
  Edit: FilePen,
  MultiEdit: FilePen,
  Write: FilePlus,
  Grep: Search,
  Glob: Search,
}

/** The one-line gist of a call. */
function summary(name: string, input: Input): string {
  switch (name) {
    case 'Bash':
      return str(input.description) || str(input.command)
    case 'Read':
    case 'Edit':
    case 'MultiEdit':
    case 'Write':
      return str(input.file_path)
    case 'Grep':
    case 'Glob':
      return str(input.pattern)
    default:
      return ''
  }
}

function Body({ name, input, result }: { name: string; input: Input; result?: ToolResult }) {
  switch (name) {
    case 'Bash':
      return (
        <>
          <Pre>{`$ ${str(input.command)}`}</Pre>
          {result && <Output result={result} />}
        </>
      )
    case 'Edit':
      return (
        <>
          <Path>{str(input.file_path)}</Path>
          <Diff before={str(input.old_string)} after={str(input.new_string)} />
          {result?.isError && <Output result={result} />}
        </>
      )
    case 'MultiEdit': {
      const edits = Array.isArray(input.edits) ? (input.edits as Input[]) : []
      return (
        <>
          <Path>{str(input.file_path)}</Path>
          {edits.map((e, i) => (
            <Diff key={i} before={str(e.old_string)} after={str(e.new_string)} />
          ))}
          {result?.isError && <Output result={result} />}
        </>
      )
    }
    case 'Write':
      return (
        <>
          <Path>{str(input.file_path)}</Path>
          <Diff before="" after={str(input.content)} />
          {result?.isError && <Output result={result} />}
        </>
      )
    case 'Read': {
      const lines = result?.text.split('\n') ?? []
      const excerpt = lines.slice(0, EXCERPT_LINES).join('\n')
      return (
        <>
          <Path>{str(input.file_path)}</Path>
          {result && (
            <Output
              result={{ ...result, text: excerpt }}
              more={lines.length > EXCERPT_LINES ? lines.length - EXCERPT_LINES : 0}
            />
          )}
        </>
      )
    }
    default:
      return (
        <>
          <Pre>{JSON.stringify(input, null, 2)}</Pre>
          {result && <Output result={result} />}
        </>
      )
  }
}

function Path({ children }: { children: string }) {
  return <div className="font-mono text-xs break-all text-muted-foreground">{children}</div>
}

function Pre({ children, className = '' }: { children: string; className?: string }) {
  return (
    <pre
      className={`max-h-80 overflow-auto rounded bg-muted/50 p-2 font-mono text-xs whitespace-pre-wrap break-words ${className}`}
    >
      {children}
    </pre>
  )
}

function Output({ result, more = 0 }: { result: ToolResult; more?: number }) {
  return (
    <>
      <Pre className={result.isError ? 'text-destructive' : ''}>{result.text || '(no output)'}</Pre>
      {more > 0 && <p className="text-xs text-muted-foreground">…and {more} more lines</p>}
    </>
  )
}

/** The old text as removed lines and the new as added: no line matching, which
 * an Edit's small, exact replacement rarely needs. */
function Diff({ before, after }: { before: string; after: string }) {
  const lines = [
    ...(before ? before.split('\n').map((l) => ({ sign: '-', l })) : []),
    ...(after ? after.split('\n').map((l) => ({ sign: '+', l })) : []),
  ]
  return (
    <pre
      className="max-h-80 overflow-auto rounded bg-muted/50 py-2 font-mono text-xs"
      aria-label="Diff"
    >
      {lines.map(({ sign, l }, i) => (
        <div
          key={i}
          className={`px-2 whitespace-pre-wrap break-words ${
            sign === '-'
              ? 'bg-red-500/10 text-red-700 dark:text-red-400'
              : 'bg-green-500/10 text-green-700 dark:text-green-400'
          }`}
        >
          {sign} {l}
        </div>
      ))}
    </pre>
  )
}
