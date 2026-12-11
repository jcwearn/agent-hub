// Pure helpers for the transcript's folded tool runs and working row, kept
// apart from the components so they can be tested on their own.
import { FilePen, FilePlus, FileText, Search, Terminal, Wrench } from 'lucide-react'
import type { Item } from '@/lib/transcript'

type Input = Record<string, unknown>

const str = (v: unknown) => (typeof v === 'string' ? v : '')

export type ToolItem = Extract<Item, { kind: 'tool' }>

/** A run of tool calls folded into one row. */
export type Row = Item | { kind: 'steps'; tools: ToolItem[] }

/** Folds each run of two or more consecutive tool calls into one entry, as
 * Claude Code does; a lone call stays its own card. */
export function group(items: Item[]): Row[] {
  const out: Row[] = []
  let run: ToolItem[] = []
  const flush = () => {
    if (run.length > 1) out.push({ kind: 'steps', tools: run })
    else out.push(...run)
    run = []
  }
  for (const it of items) {
    // A screenshot stays in view, not folded into a run of steps.
    if (it.kind === 'tool' && !it.result?.images?.length) run.push(it)
    else {
      flush()
      out.push(it)
    }
  }
  flush()
  return out
}

/** 0:42, 3:05, 1:02:09. */
export function elapsed(secs: number): string {
  const h = Math.floor(secs / 3600)
  const m = Math.floor((secs % 3600) / 60)
  const s = String(secs % 60).padStart(2, '0')
  return h ? `${h}:${String(m).padStart(2, '0')}:${s}` : `${m}:${s}`
}

export const icons: Record<string, typeof Wrench> = {
  Bash: Terminal,
  Read: FileText,
  Edit: FilePen,
  MultiEdit: FilePen,
  Write: FilePlus,
  Grep: Search,
  Glob: Search,
}

/** The one-line gist of a call. */
export function summary(name: string, input: Input): string {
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
