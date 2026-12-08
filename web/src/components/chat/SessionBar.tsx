import { useState } from 'react'
import { FolderTree, Square } from 'lucide-react'
import { Button } from '@/components/ui/button'
import type { Mode } from '@/lib/api'
import type { RateLimit, SessionState, Task } from '@/lib/transcript'

/** Models offered in the picker. The empty value leaves agent-config's
 * default. */
const MODELS = [
  { value: '', label: 'Default model' },
  { value: 'claude-opus-5-5', label: 'Opus 5.5' },
  { value: 'claude-sonnet-5-5', label: 'Sonnet 5.5' },
  { value: 'claude-haiku-5-5', label: 'Haiku 5.5' },
  { value: 'claude-fable-5-2', label: 'Fable 5.2' },
]

/** Permission modes, as Claude Code names them. */
const MODES: { value: Mode; label: string }[] = [
  { value: 'default', label: 'Ask before edits' },
  { value: 'acceptEdits', label: 'Accept edits' },
  { value: 'plan', label: 'Plan mode' },
]

const states: Record<SessionState, { label: string; dot: string }> = {
  none: { label: 'No session', dot: 'bg-muted-foreground/40' },
  starting: { label: 'Starting', dot: 'bg-amber-500 animate-pulse' },
  running: { label: 'Working', dot: 'bg-green-500 animate-pulse' },
  idle: { label: 'Idle', dot: 'bg-green-500' },
  stopped: { label: 'Stopped', dot: 'bg-muted-foreground/40' },
  crashed: { label: 'Crashed', dot: 'bg-destructive' },
}

const windows: { type: string; label: string }[] = [
  { type: 'five_hour', label: '5h' },
  { type: 'seven_day', label: '7d' },
]

export function SessionBar({
  session,
  reason,
  model,
  mode,
  rateLimits,
  onModel,
  onMode,
  onStop,
  onFiles,
}: {
  session: SessionState
  reason?: string
  model: string
  /** The session's reported mode, or the thread's when none is reported. */
  mode: string
  rateLimits: Record<string, RateLimit>
  onModel: (model: string) => Promise<void>
  onMode: (mode: Mode) => Promise<void>
  onStop: () => Promise<void>
  /** Opens the workspace's files and changes. */
  onFiles?: () => void
}) {
  const [error, setError] = useState<string | null>(null)
  const live = session === 'starting' || session === 'running' || session === 'idle'
  const s = states[session]

  const attempt = (fn: () => Promise<void>) => async () => {
    setError(null)
    try {
      await fn()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  return (
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b px-3 py-2 text-xs md:gap-x-4 md:px-6">
      <span className="flex items-center gap-2" title={reason}>
        <span className={`size-2 rounded-full ${s.dot}`} aria-hidden />
        <span>{s.label}</span>
      </span>
      {live && (
        <Button
          variant="ghost"
          size="sm"
          className="h-7 px-2 text-xs"
          aria-label="Stop session"
          title="Stop session"
          onClick={attempt(onStop)}
        >
          <Square />
          {/* On a phone the icon alone, so the bar fits one line. */}
          <span className="hidden md:inline">Stop session</span>
        </Button>
      )}
      {onFiles && (
        <Button
          variant="ghost"
          size="sm"
          className="h-7 px-2 text-xs"
          aria-label="Files"
          title="Files and changes"
          onClick={onFiles}
        >
          <FolderTree />
          <span className="hidden md:inline">Files</span>
        </Button>
      )}
      <select
        aria-label="Model"
        className="h-7 rounded-md border border-input bg-background px-2"
        value={model}
        onChange={(e) => void attempt(() => onModel(e.target.value))()}
      >
        {MODELS.some((m) => m.value === model) ? null : <option value={model}>{model}</option>}
        {MODELS.map((m) => (
          <option key={m.value} value={m.value}>
            {m.label}
          </option>
        ))}
      </select>
      <select
        aria-label="Permission mode"
        className="h-7 rounded-md border border-input bg-background px-2"
        value={mode}
        onChange={(e) => void attempt(() => onMode(e.target.value as Mode))()}
      >
        {MODES.some((m) => m.value === mode) ? null : <option value={mode}>{mode}</option>}
        {MODES.map((m) => (
          <option key={m.value} value={m.value}>
            {m.label}
          </option>
        ))}
      </select>
      <Usage rateLimits={rateLimits} />
      {error && (
        <span role="alert" className="basis-full text-destructive">
          {error}
        </span>
      )}
    </div>
  )
}

/** Plan usage per window, from the latest rate_limit_event: tokens spent as a
 * share of the window, never dollars. */
function Usage({ rateLimits }: { rateLimits: Record<string, RateLimit> }) {
  const shown = windows.filter((w) => rateLimits[w.type]?.utilization !== undefined)
  if (shown.length === 0) return null
  return (
    <span className="ml-auto hidden items-center gap-3 md:flex" aria-label="Plan usage">
      {shown.map((w) => {
        const r = rateLimits[w.type]
        const pct = Math.round((r.utilization ?? 0) * 100)
        const resets = r.resetsAt ? `, resets ${new Date(r.resetsAt).toLocaleString()}` : ''
        return (
          <span
            key={w.type}
            className="flex items-center gap-1"
            title={`${w.label} window: ${pct}% used${resets}`}
          >
            <span className="text-muted-foreground">{w.label}</span>
            <span className="h-1.5 w-12 overflow-hidden rounded-full bg-muted" aria-hidden>
              <span
                className={`block h-full ${r.status === 'allowed' ? 'bg-foreground/60' : 'bg-destructive'}`}
                style={{ width: `${Math.min(pct, 100)}%` }}
              />
            </span>
            <span>{pct}%</span>
          </span>
        )
      })}
    </span>
  )
}

/** Background tasks the agent left running, each with a Stop. */
export function TasksPanel({
  tasks,
  onStop,
}: {
  tasks: Task[]
  onStop: (id: string) => Promise<void>
}) {
  const [error, setError] = useState<string | null>(null)
  if (tasks.length === 0) return null
  return (
    <section aria-label="Running tasks" className="border-t px-3 py-2 text-xs md:px-6">
      <ul className="space-y-1">
        {tasks.map((t) => (
          <li key={t.id} className="flex items-center gap-2">
            <span className="size-2 shrink-0 animate-pulse rounded-full bg-green-500" aria-hidden />
            <span className="min-w-0 flex-1 truncate font-mono">{t.description}</span>
            <Button
              variant="ghost"
              size="sm"
              className="h-7 px-2 text-xs"
              aria-label={`Stop ${t.description}`}
              onClick={async () => {
                setError(null)
                try {
                  await onStop(t.id)
                } catch (err) {
                  setError(err instanceof Error ? err.message : String(err))
                }
              }}
            >
              Stop
            </Button>
          </li>
        ))}
      </ul>
      {error && (
        <p role="alert" className="mt-1 text-destructive">
          {error}
        </p>
      )}
    </section>
  )
}
