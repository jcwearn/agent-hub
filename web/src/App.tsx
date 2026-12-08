import { useCallback, useEffect, useState } from 'react'
import { Route, Routes, useNavigate, useParams } from 'react-router'
import { Menu, MessageSquarePlus } from 'lucide-react'

import { ChatView } from '@/components/chat/ChatView'
import { Sidebar } from '@/components/Sidebar'
import { ThreadTitle } from '@/components/ThreadTitle'
import { Button } from '@/components/ui/button'
import { Collapse } from '@/components/ui/collapse'
import { Sheet, SheetContent, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import { createThread, getMe, listThreads, renameThread, type Thread } from '@/lib/api'
import { useVisualViewport } from '@/lib/viewport'

export function App() {
  const navigate = useNavigate()
  const [threads, setThreads] = useState<Thread[] | null>(null)
  const [user, setUser] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [creating, setCreating] = useState(false)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const viewport = useVisualViewport()

  useEffect(() => {
    listThreads()
      .then(setThreads)
      .catch((err: Error) => setError(err.message))
    getMe()
      .then(setUser)
      .catch(() => setUser(null))
  }, [])

  const onCreate = useCallback(async () => {
    setCreating(true)
    try {
      const t = await createThread()
      setThreads((prev) => [t, ...(prev ?? [])])
      setDrawerOpen(false)
      navigate(`/t/${t.id}`)
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err))
    } finally {
      setCreating(false)
    }
  }, [navigate])

  const onThread = useCallback((t: Thread) => {
    setThreads((prev) => prev?.map((p) => (p.id === t.id ? t : p)) ?? null)
  }, [])

  const onRename = useCallback(
    async (id: number, title: string) => onThread(await renameThread(id, title)),
    [onThread],
  )

  const sidebar = (onNavigate?: () => void) => (
    <Sidebar
      threads={threads}
      user={user}
      creating={creating}
      onCreate={onCreate}
      onNavigate={onNavigate}
    />
  )

  // Pinned to the visible part of the screen, so the page itself never
  // scrolls: only the chat does, and the message box stays above a phone's
  // keyboard.
  return (
    <div
      className="fixed inset-x-0 top-0 flex h-dvh"
      style={
        viewport
          ? { height: viewport.height, transform: `translateY(${viewport.top}px)` }
          : undefined
      }
    >
      <aside className="hidden w-72 shrink-0 border-r bg-muted/30 md:block">{sidebar()}</aside>

      <div className="flex min-w-0 flex-1 flex-col">
        {error && (
          <div
            role="alert"
            className="border-b bg-destructive/10 px-4 py-2 text-sm text-destructive"
          >
            {error}
          </div>
        )}
        <Routes>
          <Route
            path="/"
            element={
              <Page
                drawer={<Drawer open={drawerOpen} onOpenChange={setDrawerOpen} sidebar={sidebar} />}
                header={<span className="text-base font-semibold">agent-hub</span>}
              >
                <Empty creating={creating} onCreate={onCreate} />
              </Page>
            }
          />
          <Route
            path="/t/:id"
            element={
              <ThreadPage
                threads={threads}
                onRename={onRename}
                onThread={onThread}
                drawer={<Drawer open={drawerOpen} onOpenChange={setDrawerOpen} sidebar={sidebar} />}
              />
            }
          />
          <Route
            path="*"
            element={
              <Page
                drawer={<Drawer open={drawerOpen} onOpenChange={setDrawerOpen} sidebar={sidebar} />}
                header={null}
              >
                <Centered>Page not found.</Centered>
              </Page>
            }
          />
        </Routes>
      </div>
    </div>
  )
}

function Drawer({
  open,
  onOpenChange,
  sidebar,
}: {
  open: boolean
  onOpenChange: (open: boolean) => void
  sidebar: (onNavigate?: () => void) => React.ReactNode
}) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className="h-9 w-9 shrink-0 md:hidden"
          aria-label="Open threads"
        >
          <Menu />
        </Button>
      </SheetTrigger>
      <SheetContent>
        <SheetTitle className="sr-only">Threads</SheetTitle>
        {sidebar(() => onOpenChange(false))}
      </SheetContent>
    </Sheet>
  )
}

function Page({
  drawer,
  header,
  headerHidden = false,
  scrolls = true,
  children,
}: {
  drawer: React.ReactNode
  header: React.ReactNode
  /** Fold the header away, to give the content the room. */
  headerHidden?: boolean
  /** False when the content scrolls itself, as the chat does: one
   * scrolling area, not two nested. */
  scrolls?: boolean
  children: React.ReactNode
}) {
  return (
    <>
      <Collapse open={!headerHidden}>
        <header className="flex min-h-14 items-center gap-2 border-b px-3 md:px-6">
          {drawer}
          {header}
        </header>
      </Collapse>
      <main className={`min-h-0 flex-1 ${scrolls ? 'overflow-y-auto' : 'overflow-hidden'}`}>
        {children}
      </main>
    </>
  )
}

function Centered({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-4 p-6 text-center text-sm text-muted-foreground">
      {children}
    </div>
  )
}

function Empty({ creating, onCreate }: { creating: boolean; onCreate: () => void }) {
  return (
    <Centered>
      <p>Pick a thread, or start a new one.</p>
      <Button onClick={onCreate} disabled={creating}>
        <MessageSquarePlus />
        New thread
      </Button>
    </Centered>
  )
}

function ThreadPage({
  threads,
  onRename,
  onThread,
  drawer,
}: {
  threads: Thread[] | null
  onRename: (id: number, title: string) => Promise<void>
  onThread: (t: Thread) => void
  drawer: React.ReactNode
}) {
  const { id } = useParams()
  const thread = threads?.find((t) => String(t.id) === id)
  const [headerHidden, setHeaderHidden] = useState(false)

  if (threads === null) {
    return (
      <Page drawer={drawer} header={null}>
        <Centered>Loading…</Centered>
      </Page>
    )
  }
  if (!thread) {
    return (
      <Page drawer={drawer} header={null}>
        <Centered>Thread not found.</Centered>
      </Page>
    )
  }
  return (
    <Page
      drawer={drawer}
      headerHidden={headerHidden}
      scrolls={false}
      header={
        <ThreadTitle
          key={thread.id}
          title={thread.title}
          onRename={(title) => onRename(thread.id, title)}
        />
      }
    >
      <ChatView
        key={thread.id}
        thread={thread}
        onThread={onThread}
        onHeaderHidden={setHeaderHidden}
      />
    </Page>
  )
}
