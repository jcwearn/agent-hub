import { NavLink } from 'react-router'
import { Plus } from 'lucide-react'

import { Button } from '@/components/ui/button'
import type { Thread } from '@/lib/api'
import { relativeTime } from '@/lib/time'
import { cn } from '@/lib/utils'

interface SidebarProps {
  threads: Thread[] | null
  user: string | null
  creating: boolean
  onCreate: () => void
  // Called after a thread link is followed, so the mobile drawer can close.
  onNavigate?: () => void
}

export function Sidebar({ threads, user, creating, onCreate, onNavigate }: SidebarProps) {
  return (
    <div className="flex h-full flex-col">
      <div className="flex items-center gap-2 px-4 pb-2 pt-4">
        <span className="text-sm font-semibold tracking-tight">agent-hub</span>
      </div>
      <div className="px-3 pb-3">
        <Button
          className="w-full justify-start"
          variant="outline"
          onClick={onCreate}
          disabled={creating}
        >
          <Plus />
          New thread
        </Button>
      </div>
      <nav aria-label="Threads" className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
        {threads === null ? (
          <p className="px-2 py-1 text-sm text-muted-foreground">Loading…</p>
        ) : threads.length === 0 ? (
          <p className="px-2 py-1 text-sm text-muted-foreground">No threads yet.</p>
        ) : (
          <ul className="space-y-0.5">
            {threads.map((t) => (
              <li key={t.id}>
                <NavLink
                  to={`/t/${t.id}`}
                  onClick={onNavigate}
                  className={({ isActive }) =>
                    cn(
                      'flex flex-col rounded-md px-2 py-2 text-sm hover:bg-accent',
                      isActive && 'bg-accent font-medium',
                    )
                  }
                >
                  <span className="truncate">{t.title}</span>
                  <span className="text-xs font-normal text-muted-foreground">
                    {relativeTime(t.updatedAt)}
                  </span>
                </NavLink>
              </li>
            ))}
          </ul>
        )}
      </nav>
      {user && (
        <div className="truncate border-t px-4 py-3 text-xs text-muted-foreground" title={user}>
          {user}
        </div>
      )}
    </div>
  )
}
