import { useState } from 'react'
import { ChevronDown, Ellipsis, FolderTree, RotateCcw, Square, Trash2 } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { Tooltip } from '@/components/ui/tooltip'
import type { Mode } from '@/lib/api'
import type { RateLimit, SessionState, Task, Usage } from '@/lib/transcript'
import { UsageMeter } from './UsageMeter'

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
  { value: 'auto', label: 'Auto mode' },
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

/** The thread header's session controls: state, files, and a menu with the
 * rarely needed rest. */
export function SessionHeader({
  session,
  reason,
  rateLimits,
  usage,
  onStop,
  onNewSession,
  onFiles,
  onDelete,
}: {
  session: SessionState
  reason?: string
  rateLimits: Record<string, RateLimit>
  usage: Usage
  onStop: () => Promise<void>
  /** Starts the session over in this thread, without its context. */
  onNewSession?: () => Promise<void>
  /** Opens the workspace's files and changes. */
  onFiles?: () => void
  /** Deletes the thread, after the user confirms. */
  onDelete?: () => Promise<void>
}) {
  const [error, setError] = useState<string | null>(null)
  const live = session === 'starting' || session === 'running' || session === 'idle'
  const s = states[session]
  const run = (action: () => Promise<void>) => async () => {
    setError(null)
    try {
      await action()
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    }
  }

  return (
    <div className="ml-auto flex shrink-0 items-center gap-1 text-xs">
      <Tooltip label={reason ? `${s.label}: ${reason}` : s.label}>
        <span className="flex items-center gap-2 px-2" tabIndex={0}>
          <span className={`size-2 rounded-full ${s.dot}`} aria-hidden />
          {/* On a phone the dot alone; the hidden label still names the state. */}
          <span className="sr-only md:not-sr-only">{s.label}</span>
        </span>
      </Tooltip>
      <UsageMeter usage={usage} rateLimits={rateLimits} />
      {onFiles && (
        <Tooltip label="Files and changes">
          <Button
            variant="ghost"
            size="icon"
            className="size-10 md:size-9"
            aria-label="Files"
            onClick={onFiles}
          >
            <FolderTree />
          </Button>
        </Tooltip>
      )}
      <DropdownMenu>
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon" className="size-10 md:size-9" aria-label="More">
            <Ellipsis />
          </Button>
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-64">
          {onNewSession && (session === 'running' || session === 'idle') && (
            <DropdownMenuItem onSelect={run(onNewSession)}>
              <RotateCcw aria-hidden />
              New session
            </DropdownMenuItem>
          )}
          {live && (
            <DropdownMenuItem onSelect={run(onStop)}>
              <Square aria-hidden />
              Stop session
            </DropdownMenuItem>
          )}
          {!live && <p className="px-2 py-2 text-sm text-muted-foreground">No session running.</p>}
          {onDelete && (
            <>
              <DropdownMenuSeparator />
              <DropdownMenuItem
                className="text-destructive"
                onSelect={() => {
                  if (
                    window.confirm(
                      'Delete this thread? It stops its session, and you can restore it from Recently deleted for a while. Its branches on GitHub stay.',
                    )
                  )
                    void run(onDelete)()
                }}
              >
                <Trash2 aria-hidden />
                Delete thread
              </DropdownMenuItem>
            </>
          )}
        </DropdownMenuContent>
      </DropdownMenu>
      {error && (
        <span role="alert" className="text-destructive">
          {error}
        </span>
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
