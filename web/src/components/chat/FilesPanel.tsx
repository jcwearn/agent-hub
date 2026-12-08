import { useCallback, useEffect, useState } from 'react'
import { ChevronLeft, File, Folder, Link2, RefreshCw } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet'
import {
  listFiles,
  readFile,
  repoDiff,
  type FileContent,
  type Listing,
  type RepoDiff,
} from '@/lib/api'
import type { WorkspaceRepo } from '@/lib/transcript'
import { cn } from '@/lib/utils'

type Tab = 'files' | 'changes'

const message = (err: unknown) => (err instanceof Error ? err.message : String(err))

/**
 * The live session's workspace, in a panel beside the chat: its files, and
 * each repo's uncommitted changes. Everything is fetched from the session
 * when shown, so it needs one running.
 */
export function FilesPanel({
  threadId,
  repos,
  open,
  onOpenChange,
}: {
  threadId: number
  /** The workspace's repos, as the session last reported them. */
  repos: WorkspaceRepo[]
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const [tab, setTab] = useState<Tab>('files')
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent className="right-0 left-auto w-full max-w-3xl border-r-0 border-l">
        <div className="flex items-center gap-1 border-b px-3 py-2 pr-10">
          <SheetTitle className="mr-2 text-sm font-semibold">Workspace</SheetTitle>
          <div role="tablist" aria-label="Workspace" className="flex gap-1">
            {(['files', 'changes'] as const).map((t) => (
              <Button
                key={t}
                role="tab"
                aria-selected={tab === t}
                variant={tab === t ? 'secondary' : 'ghost'}
                size="sm"
                className="h-7 px-2 text-xs"
                onClick={() => setTab(t)}
              >
                {t === 'files' ? 'Files' : 'Changes'}
              </Button>
            ))}
          </div>
        </div>
        <div role="tabpanel" className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
          {open && tab === 'files' && <Browser threadId={threadId} />}
          {open && tab === 'changes' && <Changes threadId={threadId} repos={repos} />}
        </div>
      </SheetContent>
    </Sheet>
  )
}

/** Fetches with fetcher whenever it changes or reload is called. While a
 * fetch is out the last result stays, marked loading. */
function useFetched<T>(fetcher: () => Promise<T>) {
  const [n, setN] = useState(0)
  const [state, setState] = useState<{
    fetcher?: () => Promise<T>
    n?: number
    data?: T
    error?: string
  }>({})
  useEffect(() => {
    let live = true
    fetcher().then(
      (data) => live && setState({ fetcher, n, data }),
      (err: unknown) => live && setState({ fetcher, n, error: message(err) }),
    )
    return () => {
      live = false
    }
  }, [fetcher, n])
  const reload = useCallback(() => setN((x) => x + 1), [])
  const current = state.fetcher === fetcher
  return {
    // A different path's result is not shown while the new one loads.
    data: current ? state.data : undefined,
    error: current ? state.error : undefined,
    loading: !current || state.n !== n,
    reload,
  }
}

function Toolbar({ children, onReload }: { children: React.ReactNode; onReload: () => void }) {
  return (
    <div className="sticky top-0 z-10 flex items-center gap-2 border-b bg-background px-3 py-1.5 text-xs">
      <div className="flex min-w-0 flex-1 items-center gap-1">{children}</div>
      <Button
        variant="ghost"
        size="icon"
        className="size-7 shrink-0"
        aria-label="Refresh"
        onClick={onReload}
      >
        <RefreshCw />
      </Button>
    </div>
  )
}

function Status({ loading, error }: { loading: boolean; error?: string }) {
  if (error)
    return (
      <p role="alert" className="p-4 text-sm text-destructive">
        {error}
      </p>
    )
  if (loading) return <p className="p-4 text-sm text-muted-foreground">Loading…</p>
  return null
}

const size = (n: number) =>
  n < 1024
    ? `${n} B`
    : n < 1 << 20
      ? `${(n / 1024).toFixed(1)} KB`
      : `${(n / (1 << 20)).toFixed(1)} MB`

/** A directory listing, or the file picked from one. */
function Browser({ threadId }: { threadId: number }) {
  const [dir, setDir] = useState('')
  const [file, setFile] = useState<string | null>(null)
  const join = (name: string) => (dir ? `${dir}/${name}` : name)

  if (file !== null) return <Viewer threadId={threadId} path={file} onBack={() => setFile(null)} />
  return (
    <Directory
      threadId={threadId}
      path={dir}
      onDir={setDir}
      onFile={(name) => setFile(join(name))}
    />
  )
}

function Directory({
  threadId,
  path,
  onDir,
  onFile,
}: {
  threadId: number
  path: string
  onDir: (path: string) => void
  onFile: (name: string) => void
}) {
  const fetcher = useCallback(() => listFiles(threadId, path), [threadId, path])
  const { data, error, loading, reload } = useFetched<Listing>(fetcher)
  const parts = path ? path.split('/') : []
  return (
    <>
      <Toolbar onReload={reload}>
        <nav aria-label="Path" className="flex min-w-0 flex-wrap items-center gap-0.5 font-mono">
          <button type="button" className="hover:underline" onClick={() => onDir('')}>
            workspace
          </button>
          {parts.map((p, i) => (
            <span key={i} className="flex items-center gap-0.5">
              <span className="text-muted-foreground">/</span>
              <button
                type="button"
                className="hover:underline"
                onClick={() => onDir(parts.slice(0, i + 1).join('/'))}
              >
                {p}
              </button>
            </span>
          ))}
        </nav>
      </Toolbar>
      <Status loading={loading && !data} error={error} />
      {data && !error && (
        <ul aria-label="Files" className="py-1 text-sm">
          {data.entries.length === 0 && <li className="px-4 py-2 text-muted-foreground">Empty.</li>}
          {data.entries.map((e) => {
            const Icon = e.type === 'dir' ? Folder : e.type === 'symlink' ? Link2 : File
            return (
              <li key={e.name}>
                <button
                  type="button"
                  className="flex w-full items-center gap-2 px-4 py-2 text-left hover:bg-accent md:py-1"
                  onClick={() =>
                    e.type === 'dir' ? onDir(path ? `${path}/${e.name}` : e.name) : onFile(e.name)
                  }
                >
                  <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                  <span className="min-w-0 flex-1 truncate font-mono text-xs">{e.name}</span>
                  {e.type === 'file' && (
                    <span className="text-xs text-muted-foreground">{size(e.size)}</span>
                  )}
                </button>
              </li>
            )
          })}
          {data.truncated && (
            <li className="px-4 py-2 text-xs text-muted-foreground">
              Only the first 1000 entries are shown.
            </li>
          )}
        </ul>
      )}
    </>
  )
}

function Viewer({
  threadId,
  path,
  onBack,
}: {
  threadId: number
  path: string
  onBack: () => void
}) {
  const fetcher = useCallback(() => readFile(threadId, path), [threadId, path])
  const { data, error, loading, reload } = useFetched<FileContent>(fetcher)
  return (
    <>
      <Toolbar onReload={reload}>
        <Button variant="ghost" size="icon" className="size-7" aria-label="Back" onClick={onBack}>
          <ChevronLeft />
        </Button>
        <span className="truncate font-mono">{path}</span>
      </Toolbar>
      <Status loading={loading && !data} error={error} />
      {data && !error && (
        <>
          {(data.binary || data.truncated) && (
            <p className="px-4 pt-3 text-xs text-muted-foreground">
              {data.binary
                ? `A binary file (${size(data.size)}): not shown.`
                : `Only the first 512 KB of ${size(data.size)} is shown.`}
            </p>
          )}
          {!data.binary && (
            <pre className="overflow-x-auto p-4 font-mono text-xs leading-relaxed">{data.text}</pre>
          )}
        </>
      )}
    </>
  )
}

function Changes({ threadId, repos }: { threadId: number; repos: WorkspaceRepo[] }) {
  const dirs = repos.filter((r) => r.dir)
  const [picked, setPicked] = useState<string | null>(null)
  const dir = picked && dirs.some((r) => r.dir === picked) ? picked : (dirs[0]?.dir ?? null)
  if (!dir)
    return (
      <p className="p-4 text-sm text-muted-foreground">
        No repos in the workspace yet. Name one with @ in a message.
      </p>
    )
  return (
    <>
      {dirs.length > 1 && (
        <div className="border-b px-3 py-2">
          <select
            aria-label="Repo"
            className="h-7 rounded-md border border-input bg-background px-2 text-xs"
            value={dir}
            onChange={(e) => setPicked(e.target.value)}
          >
            {dirs.map((r) => (
              <option key={r.dir} value={r.dir}>
                {r.repo}
              </option>
            ))}
          </select>
        </div>
      )}
      <Diff key={dir} threadId={threadId} dir={dir} />
    </>
  )
}

const statusLabel = (s: string) =>
  s === '??'
    ? 'new'
    : s.includes('D')
      ? 'deleted'
      : s.includes('R')
        ? 'renamed'
        : s.includes('A')
          ? 'added'
          : 'modified'

function Diff({ threadId, dir }: { threadId: number; dir: string }) {
  const fetcher = useCallback(() => repoDiff(threadId, dir), [threadId, dir])
  const { data, error, loading, reload } = useFetched<RepoDiff>(fetcher)
  return (
    <>
      <Toolbar onReload={reload}>
        <span className="truncate font-mono">
          {dir}
          {data?.branch ? ` on ${data.branch}` : ''}
        </span>
      </Toolbar>
      <Status loading={loading && !data} error={error} />
      {data && !error && (
        <>
          {data.changes.length === 0 ? (
            <p className="p-4 text-sm text-muted-foreground">No uncommitted changes.</p>
          ) : (
            <ul aria-label="Changed files" className="border-b py-1 font-mono text-xs">
              {data.changes.map((c) => (
                <li key={c.path} className="flex gap-3 px-4 py-0.5">
                  <span className="w-16 shrink-0 text-muted-foreground">
                    {statusLabel(c.status)}
                  </span>
                  <span className="truncate">{c.path}</span>
                </li>
              ))}
            </ul>
          )}
          {data.diff && <DiffText text={data.diff} />}
          {data.truncated && (
            <p className="px-4 py-2 text-xs text-muted-foreground">
              The diff is cut short: it is too big to show in full.
            </p>
          )}
        </>
      )}
    </>
  )
}

/** A unified diff, its lines coloured by what they are. */
export function DiffText({ text }: { text: string }) {
  return (
    <pre
      aria-label="Diff"
      className="overflow-x-auto py-2 font-mono text-xs leading-relaxed whitespace-pre-wrap break-all md:whitespace-pre md:break-normal"
    >
      {text.split('\n').map((line, i) => (
        <div
          key={i}
          className={cn(
            'px-4',
            line.startsWith('diff --git') &&
              'mt-3 border-t pt-2 font-semibold first:mt-0 first:border-t-0',
            line.startsWith('@@') && 'bg-blue-500/10 text-blue-700 dark:text-blue-300',
            line.startsWith('+') &&
              !line.startsWith('+++') &&
              'bg-green-500/15 text-green-800 dark:text-green-300',
            line.startsWith('-') &&
              !line.startsWith('---') &&
              'bg-red-500/15 text-red-800 dark:text-red-300',
          )}
        >
          {line || ' '}
        </div>
      ))}
    </pre>
  )
}
