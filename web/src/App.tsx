import { useCallback, useEffect, useState } from 'react'
import { Route, Routes, useNavigate, useParams } from 'react-router'
import { Menu, MessageSquarePlus } from 'lucide-react'

import { ChatView } from '@/components/chat/ChatView'
import { Sidebar } from '@/components/Sidebar'
import { ThreadTitle } from '@/components/ThreadTitle'
import { Button } from '@/components/ui/button'
import { Sheet, SheetContent, SheetTitle, SheetTrigger } from '@/components/ui/sheet'
import {
  createThread,
  deletedThreads,
  deleteThread,
  getMe,
  listThreads,
  renameThread,
  restoreThread,
  type DeletedThread,
  type Thread,
} from '@/lib/api'
import { useVisualViewport } from '@/lib/viewport'

export function App() {
  const navigate = useNavigate()
  const [threads, setThreads] = useState<Thread[] | null>(null)
  const [deleted, setDeleted] = useState<DeletedThread[]>([])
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
    deletedThreads()
      .then(setDeleted)
      .catch(() => {})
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

  const onDelete = useCallback(
    async (id: number) => {
      await deleteThread(id)
      setThreads((prev) => prev?.filter((p) => p.id !== id) ?? null)
      navigate('/')
      deletedThreads()
        .then(setDeleted)
        .catch(() => {})
    },
    [navigate],
  )

  const onRestore = useCallback(async (id: number) => {
    const t = await restoreThread(id)
    setDeleted((prev) => prev.filter((d) => d.id !== id))
    setThreads((prev) =>
      [t, ...(prev ?? [])].sort((a, b) => b.updatedAt.localeCompare(a.updatedAt) || b.id - a.id),
    )
  }, [])

  const onRename = useCallback(
    async (id: number, title: string) => onThread(await renameThread(id, title)),
    [onThread],
  )

  const sidebar = (onNavigate?: () => void) => (
    <Sidebar
      threads={threads}
      deleted={deleted}
      onRestore={onRestore}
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
      // Inside the notch, status bar and home indicator once installed to a
      // home screen (viewport-fit=cover).
      className="fixed inset-x-0 top-0 flex h-dvh pt-[env(safe-area-inset-top)] pr-[env(safe-area-inset-right)] pb-[env(safe-area-inset-bottom)] pl-[env(safe-area-inset-left)]"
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
                onDelete={onDelete}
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
  children,
}: {
  drawer: React.ReactNode
  header: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <>
      <header className="flex min-h-14 items-center gap-2 border-b px-3 md:px-6">
        {drawer}
        {header}
      </header>
      <main className="min-h-0 flex-1 overflow-y-auto">{children}</main>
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
  onDelete,
  drawer,
}: {
  threads: Thread[] | null
  onRename: (id: number, title: string) => Promise<void>
  onThread: (t: Thread) => void
  onDelete: (id: number) => Promise<void>
  drawer: React.ReactNode
}) {
  const { id } = useParams()
  const thread = threads?.find((t) => String(t.id) === id)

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
  // The chat draws its own header, with the session's controls beside the
  // title, and scrolls itself.
  return (
    <main className="min-h-0 flex-1 overflow-hidden">
      <ChatView
        key={thread.id}
        thread={thread}
        onThread={onThread}
        onDelete={() => onDelete(thread.id)}
        leading={
          <>
            {drawer}
            <ThreadTitle
              key={thread.id}
              title={thread.title}
              onRename={(title) => onRename(thread.id, title)}
            />
          </>
        }
      />
    </main>
  )
}
