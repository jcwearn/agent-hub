import { useCallback, useEffect, useLayoutEffect, useRef } from 'react'
import {
  decidePermission,
  interrupt,
  sendMessage,
  setMode,
  setModel,
  stopSession,
  stopTask,
  type Mode,
  type Thread,
} from '@/lib/api'
import { useThreadEvents } from '@/lib/events'
import { Composer } from './Composer'
import { MessageList } from './MessageList'
import { SessionBar, TasksPanel } from './SessionBar'

/** How close to the bottom counts as following along. */
const FOLLOW_PX = 120

/** One thread's chat. Mount it with key={thread.id}: its transcript belongs
 * to one thread. */
export function ChatView({ thread, onThread }: { thread: Thread; onThread: (t: Thread) => void }) {
  const { transcript, connected } = useThreadEvents(thread.id)
  const scroller = useRef<HTMLDivElement>(null)
  const following = useRef(true)

  // Stay at the bottom while new output arrives, unless the user scrolled up.
  useLayoutEffect(() => {
    const el = scroller.current
    if (el && following.current) el.scrollTop = el.scrollHeight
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
    async (text: string) => {
      following.current = true
      if (openPlanId) await decidePermission(id, openPlanId, { allow: false, message: text })
      else await sendMessage(id, crypto.randomUUID(), text)
    },
    [id, openPlanId],
  )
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
      <SessionBar
        session={transcript.session}
        reason={transcript.sessionReason}
        model={thread.model ?? ''}
        mode={transcript.mode || thread.mode}
        rateLimits={transcript.rateLimits}
        onModel={onModel}
        onMode={onMode}
        onStop={() => stopSession(id)}
      />
      {!connected && transcript.lastSeq > 0 && (
        <p className="border-b bg-muted/40 px-3 py-1 text-xs text-muted-foreground md:px-6">
          Reconnecting…
        </p>
      )}
      <div ref={scroller} className="min-h-0 flex-1 overflow-y-auto">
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
        onSend={onSend}
        onInterrupt={() => interrupt(id)}
      />
    </div>
  )
}
