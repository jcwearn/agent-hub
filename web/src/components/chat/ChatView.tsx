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
  stopTask,
  type Mode,
  type Thread,
} from '@/lib/api'
import { useThreadEvents } from '@/lib/events'
import { mentionedRepos } from '@/lib/mentions'
import { headerHiddenAfter } from '@/lib/viewport'
import { Collapse } from '@/components/ui/collapse'
import { Composer, type Command } from './Composer'
import { MessageList } from './MessageList'
import { RepoChips } from './RepoChips'
import { FilesPanel } from './FilesPanel'
import { SessionBar, TasksPanel } from './SessionBar'

/** How close to the bottom counts as following along. */
const FOLLOW_PX = 120

/** A phone: the header gives the chat its room while typing or reading. */
const narrow = () =>
  typeof window.matchMedia === 'function' && window.matchMedia('(max-width: 767px)').matches

/** One thread's chat. Mount it with key={thread.id}: its transcript belongs
 * to one thread. */
export function ChatView({
  thread,
  onThread,
  onHeaderHidden,
}: {
  thread: Thread
  onThread: (t: Thread) => void
  /** Told when the page's header should fold away with this view's own. */
  onHeaderHidden?: (hidden: boolean) => void
}) {
  const { transcript, connected } = useThreadEvents(thread.id)
  const scroller = useRef<HTMLDivElement>(null)
  const following = useRef(true)
  /** The scroll position last seen, by the user or by following along. */
  const lastTop = useRef(0)
  const [typing, setTyping] = useState(false)
  const [filesOpen, setFilesOpen] = useState(false)
  const [scrolledDown, setScrolledDown] = useState(false)
  const headerHidden = narrow() && (typing || scrolledDown)
  useEffect(() => onHeaderHidden?.(headerHidden), [headerHidden, onHeaderHidden])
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
      // Following new output is not the user scrolling down.
      lastTop.current = el.scrollTop
    }
  })

  useEffect(() => {
    const el = scroller.current
    if (!el) return
    const onScroll = () => {
      following.current = el.scrollHeight - el.scrollTop - el.clientHeight < FOLLOW_PX
      const hidden = headerHiddenAfter(lastTop.current, el.scrollTop)
      if (hidden !== null) {
        setScrolledDown(hidden)
        lastTop.current = el.scrollTop
      }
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

  return (
    <div className="flex h-full flex-col">
      <Collapse open={!headerHidden}>
        <SessionBar
          session={transcript.session}
          reason={transcript.sessionReason}
          model={thread.model ?? ''}
          mode={transcript.mode || thread.mode}
          rateLimits={transcript.rateLimits}
          onModel={onModel}
          onMode={onMode}
          onStop={() => stopSession(id)}
          onFiles={() => setFilesOpen(true)}
        />
        <RepoChips threadId={id} busy={transcript.turnId !== null} errors={checkoutErrors} />
      </Collapse>
      {!connected && transcript.lastSeq > 0 && (
        <p className="border-b bg-muted/40 px-3 py-1 text-xs text-muted-foreground md:px-6">
          Reconnecting…
        </p>
      )}
      <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        {transcript.items.length === 0 && !transcript.streaming ? (
          <p className="p-6 text-center text-sm text-muted-foreground">
            Send a message to start. The agent works in this thread&apos;s own workspace.
          </p>
        ) : (
          <MessageList threadId={id} items={transcript.items} streaming={transcript.streaming} />
        )}
      </div>
      <TasksPanel tasks={transcript.tasks} onStop={(taskId) => stopTask(id, taskId)} />
      <Composer
        busy={transcript.turnId !== null}
        planOpen={openPlanId !== null}
        repos={repos}
        commands={commands}
        onFocusChange={setTyping}
        onUpload={onUpload}
        onSend={onSend}
        onInterrupt={() => interrupt(id)}
      />
      <FilesPanel
        threadId={id}
        repos={transcript.workspace.repos}
        open={filesOpen}
        onOpenChange={setFilesOpen}
      />
    </div>
  )
}
