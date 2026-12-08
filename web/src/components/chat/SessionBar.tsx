import { useEffect, useRef, useState } from 'react'
import { ChevronDown, Ellipsis, FolderTree, Square } from 'lucide-react'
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
  starting: { label: 'Starting', dot: 'bg-foreground/40 animate-pulse' },
  running: { label: 'Working', dot: 'bg-foreground/50 animate-pulse' },
  idle: { label: 'Idle', dot: 'bg-transparent' },
  stopped: { label: 'Stopped', dot: 'bg-muted-foreground/40' },
  crashed: { label: 'Crashed', dot: 'bg-destructive' },
}

const windows: { type: string; label: string }[] = [
  { type: 'five_hour', label: '5h' },
  { type: 'seven_day', label: '7d' },
]

/** The thread header's session controls: state, files, and a menu with the
 * rarely needed rest. */
export function SessionHeader({
  session,
  reason,
  rateLimits,
  onStop,
  onFiles,
}: {
  session: SessionState
  reason?: string
  rateLimits: Record<string, RateLimit>
  onStop: () => Promise<void>
  /** Opens the workspace's files and changes. */
  onFiles?: () => void
}) {
  const [error, setError] = useState<string | null>(null)
  const live = session === 'starting' || session === 'running' || session === 'idle'
  const s = states[session]

  return (
    <div className="ml-auto flex shrink-0 items-center gap-1 text-xs">
      <span
        className="flex items-center gap-2 px-2"
        title={reason ? `${s.label}: ${reason}` : s.label}
      >
        <span className={`size-2 rounded-full ${s.dot}`} aria-hidden />
        {/* On a phone the dot alone; its title and the label name the state. */}
        <span className="sr-only md:not-sr-only">{s.label}</span>
      </span>
      {onFiles && (
        <Button
          variant="ghost"
          size="icon"
          className="size-10 md:size-9"
          aria-label="Files"
          title="Files and changes"
          onClick={onFiles}
        >
          <FolderTree />
        </Button>
      )}
      <MoreMenu>
        {live && (
          <button
            type="button"
            role="menuitem"
            className="flex w-full items-center gap-2 rounded px-2 py-2 text-left text-sm hover:bg-accent"
            onClick={async () => {
              setError(null)
              try {
                await onStop()
              } catch (err) {
                setError(err instanceof Error ? err.message : String(err))
              }
            }}
          >
            <Square className="size-4" aria-hidden />
            Stop session
          </button>
        )}
        <Usage rateLimits={rateLimits} />
        {!live && Object.keys(rateLimits).length === 0 && (
          <p className="px-2 py-2 text-sm text-muted-foreground">No session running.</p>
        )}
      </MoreMenu>
      {error && (
        <span role="alert" className="text-destructive">
          {error}
        </span>
      )}
    </div>
  )
}

/** A "⋯" button opening a small menu, closed by a pick, a click outside or
 * Escape. */
function MoreMenu({ children }: { children: React.ReactNode }) {
  const [open, setOpen] = useState(false)
  const ref = useRef<HTMLDivElement>(null)
  useEffect(() => {
    if (!open) return
    const away = (e: PointerEvent) => {
      if (!ref.current?.contains(e.target as Node)) setOpen(false)
    }
    const esc = (e: globalThis.KeyboardEvent) => e.key === 'Escape' && setOpen(false)
    document.addEventListener('pointerdown', away)
    document.addEventListener('keydown', esc)
    return () => {
      document.removeEventListener('pointerdown', away)
      document.removeEventListener('keydown', esc)
    }
  }, [open])
  return (
    <div ref={ref} className="relative">
      <Button
        variant="ghost"
        size="icon"
        className="size-10 md:size-9"
        aria-label="More"
        aria-haspopup="menu"
        aria-expanded={open}
        onClick={() => setOpen((o) => !o)}
      >
        <Ellipsis />
      </Button>
      {open && (
        <div
          role="menu"
          className="absolute top-full right-0 z-20 mt-1 w-64 rounded-md border bg-popover p-1 text-popover-foreground shadow-md"
          onClick={(e) => {
            if ((e.target as HTMLElement).closest('[role=menuitem]')) setOpen(false)
          }}
        >
          {children}
        </div>
      )}
    </div>
  )
}

/** The thread's model and permission mode, as quiet pickers under the
 * message box. */
export function SessionSettings({
  model,
  mode,
  onModel,
  onMode,
}: {
  model: string
  /** The session's reported mode, or the thread's when none is reported. */
  mode: string
  onModel: (model: string) => Promise<void>
  onMode: (mode: Mode) => Promise<void>
}) {
  const [error, setError] = useState<string | null>(null)
  const attempt = (fn: () => Promise<void>) => async () => {
    setError(null)
    try {
      await fn()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }
  const quiet =
    'field-sizing-content h-10 cursor-pointer appearance-none rounded-md bg-transparent pr-6 pl-2 text-xs text-muted-foreground hover:bg-accent hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none md:h-8'

  return (
    <div className="flex flex-wrap items-center justify-end gap-1">
      {error && (
        <span role="alert" className="mr-auto text-xs text-destructive">
          {error}
        </span>
      )}
      <span className="relative">
        <select
          aria-label="Model"
          className={quiet}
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
        <ChevronDown
          className="pointer-events-none absolute top-1/2 right-1.5 size-3 -translate-y-1/2 text-muted-foreground"
          aria-hidden
        />
      </span>
      <span className="relative">
        <select
          aria-label="Permission mode"
          className={quiet}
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
        <ChevronDown
          className="pointer-events-none absolute top-1/2 right-1.5 size-3 -translate-y-1/2 text-muted-foreground"
          aria-hidden
        />
      </span>
    </div>
  )
}

/** Plan usage per window, from the latest rate_limit_event: tokens spent as a
 * share of the window, never dollars. */
function Usage({ rateLimits }: { rateLimits: Record<string, RateLimit> }) {
  const shown = windows.filter((w) => rateLimits[w.type]?.utilization !== undefined)
  if (shown.length === 0) return null
  return (
    <div className="space-y-1 px-2 py-2 text-xs" aria-label="Plan usage">
      <p className="text-muted-foreground">Plan usage</p>
      {shown.map((w) => {
        const r = rateLimits[w.type]
        const pct = Math.round((r.utilization ?? 0) * 100)
        const resets = r.resetsAt ? `, resets ${new Date(r.resetsAt).toLocaleString()}` : ''
        return (
          <span
            key={w.type}
            className="flex items-center gap-2"
            title={`${w.label} window: ${pct}% used${resets}`}
          >
            <span className="w-6 text-muted-foreground">{w.label}</span>
            <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-muted" aria-hidden>
              <span
                className={`block h-full ${r.status === 'allowed' ? 'bg-foreground/60' : 'bg-destructive'}`}
                style={{ width: `${Math.min(pct, 100)}%` }}
              />
            </span>
            <span>{pct}%</span>
          </span>
        )
      })}
    </div>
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
            <span
              className="size-2 shrink-0 animate-pulse rounded-full bg-foreground/50"
              aria-hidden
            />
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
