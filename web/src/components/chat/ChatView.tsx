import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import {
  decidePermission,
  interrupt,
  listRepos,
  sendMessage,
  uploadAttachment,
  setMode,
  setModel,
  stopSession,
  newSession,
  stopTask,
  DEFAULT_TITLE,
  type Mode,
  type Thread,
} from '@/lib/api'
import { useThreadEvents } from '@/lib/events'
import { activity } from '@/lib/transcript'
import { mentionedRepos } from '@/lib/mentions'
import { nextMode } from '@/lib/modes'
import { Composer, type Command } from './Composer'
import { MessageList } from './MessageList'
import { RepoChips } from './RepoChips'
import { FilesPanel } from './FilesPanel'
import { SessionHeader, SessionSettings, TasksPanel } from './SessionBar'

/** How close to the bottom counts as following along. */
const FOLLOW_PX = 120

/** One thread's chat. Mount it with key={thread.id}: its transcript belongs
 * to one thread. */
export function ChatView({
  thread,
  onThread,
  onDelete,
  leading,
}: {
  thread: Thread
  onThread: (t: Thread) => void
  /** Deletes the thread. */
  onDelete?: () => Promise<void>
  /** The start of the header row: the drawer button and the title. */
  leading?: React.ReactNode
}) {
  const { transcript, connected } = useThreadEvents(thread.id)
  const scroller = useRef<HTMLDivElement>(null)
  const following = useRef(true)
  const [filesOpen, setFilesOpen] = useState(false)
  const [repos, setRepos] = useState<string[]>([])

  // The repos a message can name. Without them @ just completes nothing.
  useEffect(() => {
    let live = true
    listRepos()
      .then((r) => live && setRepos(r.map((x) => x.full_name)))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [])

  // A title given from the first message reaches the sidebar and header,
  // only while the thread is unnamed: a replayed event must not undo a
  // rename made since.
  const autoTitle = transcript.title
  useEffect(() => {
    if (autoTitle && thread.title === DEFAULT_TITLE) onThread({ ...thread, title: autoTitle })
  }, [autoTitle, thread, onThread])

  const { slashCommands, workspace } = transcript
  // The session's commands, and the repos' skills by the names the agent
  // knows them by (the SDK's list names those by their frontmatter).
  const commands = useMemo<Command[]>(() => {
    const byName = new Map<string, Command>()
    for (const s of workspace.skills)
      byName.set(s.name, { name: s.name, description: s.description })
    for (const c of slashCommands) if (!byName.has(c)) byName.set(c, { name: c })
    return [...byName.values()]
  }, [slashCommands, workspace.skills])
  const checkoutErrors = Object.fromEntries(
    workspace.repos.filter((r) => r.error).map((r) => [r.repo, r.error]),
  )

  // Stay at the bottom while new output arrives, unless the user scrolled up.
  useLayoutEffect(() => {
    const el = scroller.current
    if (el && following.current) {
      el.scrollTop = el.scrollHeight
    }
  })

  useEffect(() => {
    const el = scroller.current
    if (!el) return
    const onScroll = () => {
      following.current = el.scrollHeight - el.scrollTop - el.clientHeight < FOLLOW_PX
    }
    el.addEventListener('scroll', onScroll, { passive: true })
    return () => el.removeEventListener('scroll', onScroll)
  }, [])

  const id = thread.id
  // A plan waiting for approval takes a reply as feedback, as Claude Code
  // does: the plan card's "Keep planning" with this text.
  const openPlan = transcript.items.findLast(
    (it) =>
      it.kind === 'permission' && it.toolName === 'ExitPlanMode' && !it.decision && !it.expired,
  )
  const openPlanId = openPlan?.kind === 'permission' ? openPlan.id : null
  const onSend = useCallback(
    async (text: string, attachments: number[]) => {
      following.current = true
      if (openPlanId) await decidePermission(id, openPlanId, { allow: false, message: text })
      else
        await sendMessage(id, crypto.randomUUID(), text, mentionedRepos(text, repos), attachments)
    },
    [id, openPlanId, repos],
  )
  const onUpload = useCallback((file: File) => uploadAttachment(id, file), [id])
  const onModel = useCallback(
    async (model: string) => onThread(await setModel(id, model || null)),
    [id, onThread],
  )
  const onMode = useCallback(
    async (mode: Mode) => onThread(await setMode(id, mode)),
    [id, onThread],
  )

  // A new thread centres a greeting and the message box, as claude.ai does.
  // The elements keep their places either way, so the composer (and what is
  // typed in it) survives the first message.
  const empty = transcript.items.length === 0 && !transcript.streaming
  const working = activity(transcript)

  return (
    <div className="flex h-full flex-col">
      <header className="flex min-h-14 flex-wrap items-center gap-x-2 border-b px-3 md:px-6">
        {leading}
        <div className="order-last w-full empty:hidden md:order-none md:w-auto md:min-w-0 md:flex-1">
          <RepoChips threadId={id} busy={transcript.turnId !== null} errors={checkoutErrors} />
        </div>
        <SessionHeader
          session={transcript.session}
          reason={transcript.sessionReason}
          rateLimits={transcript.rateLimits}
          usage={transcript.usage}
          onStop={() => stopSession(id)}
          onNewSession={() => newSession(id)}
          onFiles={() => setFilesOpen(true)}
          onDelete={onDelete}
        />
      </header>
      {!connected && transcript.lastSeq > 0 && (
        <p className="border-b bg-muted/40 px-3 py-1 text-xs text-muted-foreground md:px-6">
          Reconnecting…
        </p>
      )}
      <div
        ref={scroller}
        className={
          empty
            ? 'flex min-h-0 flex-1 flex-col justify-end px-3 pb-6'
            : 'min-h-0 flex-1 overflow-y-auto overscroll-contain'
        }
      >
        {empty ? (
          <div className="mx-auto w-full max-w-3xl text-center">
            <h2 className="text-2xl font-medium tracking-tight">What should we work on?</h2>
            <p className="mt-2 text-sm text-muted-foreground">
              Name a repo with @. The agent works in this thread&apos;s own workspace.
            </p>
          </div>
        ) : (
          <MessageList
            threadId={id}
            items={transcript.items}
            streaming={transcript.streaming}
            usage={transcript.usage}
            working={working ? { activity: working, since: transcript.turnStartedAt } : undefined}
          />
        )}
      </div>
      <TasksPanel tasks={transcript.tasks} onStop={(taskId) => stopTask(id, taskId)} />
      <Composer
        busy={transcript.turnId !== null}
        planOpen={openPlanId !== null}
        repos={repos}
        commands={commands}
        onUpload={onUpload}
        onSend={onSend}
        onInterrupt={() => interrupt(id)}
        onCycleMode={() => onMode(nextMode(transcript.mode || thread.mode))}
        footer={
          <SessionSettings
            model={thread.model ?? ''}
            mode={transcript.mode || thread.mode}
            onModel={onModel}
            onMode={onMode}
          />
        }
      />
      <div className={empty ? 'min-h-0 flex-1' : 'hidden'} aria-hidden />
      <FilesPanel
        threadId={id}
        repos={transcript.workspace.repos}
        open={filesOpen}
        onOpenChange={setFilesOpen}
      />
    </div>
  )
}
