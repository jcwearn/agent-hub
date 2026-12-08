import { useEffect, useRef, useState } from 'react'
import { GitBranch, GitPullRequest } from 'lucide-react'
import { threadRepos, type PullRequest, type ThreadRepo } from '@/lib/api'
import { cn } from '@/lib/utils'

const prStyle: Record<string, string> = {
  open: 'border-green-600/40 text-green-700 dark:text-green-400',
  draft: 'border-muted-foreground/40 text-muted-foreground',
  merged: 'border-purple-600/40 text-purple-700 dark:text-purple-400',
  closed: 'border-destructive/40 text-destructive',
}

const prLabel = (pr: PullRequest) => (pr.draft && pr.state === 'open' ? 'draft' : pr.state)

/**
 * The thread's repos, each with the agent/ branches it created and their
 * pull requests, linking to GitHub. Fetched when it mounts and each time a
 * turn ends: repos are named, branches pushed and PRs opened during turns.
 */
export function RepoChips({
  threadId,
  busy,
  errors = {},
}: {
  threadId: number
  /** A turn is running. */
  busy: boolean
  /** Why a repo could not be checked out, by full name. */
  errors?: Record<string, string>
}) {
  const [repos, setRepos] = useState<ThreadRepo[]>([])
  const fetched = useRef(false)

  useEffect(() => {
    if (busy && fetched.current) return
    fetched.current = true
    let live = true
    threadRepos(threadId)
      .then((r) => live && setRepos(r))
      .catch(() => {})
    return () => {
      live = false
    }
  }, [threadId, busy])

  if (!repos.length) return null
  return (
    <ul
      aria-label="Repos"
      className="flex gap-2 overflow-x-auto border-b px-3 py-1.5 text-xs md:flex-wrap md:px-6"
    >
      {repos.map((r) => {
        const error = Object.entries(errors).find(
          ([name]) => name.toLowerCase() === r.repo.toLowerCase(),
        )?.[1]
        return (
          <li
            key={r.repo}
            className={cn(
              'flex shrink-0 items-center gap-1.5 rounded-full border px-2.5 py-1',
              error && 'border-destructive/50',
            )}
            title={error ? `Not checked out: ${error}` : undefined}
          >
            <a
              href={r.url}
              target="_blank"
              rel="noreferrer"
              className="font-medium hover:underline"
            >
              {r.repo.slice(r.repo.indexOf('/') + 1)}
            </a>
            {error && <span className="text-destructive">not checked out</span>}
            {r.branches.map((b) =>
              b.pr ? (
                <a
                  key={b.name}
                  href={b.pr.url}
                  target="_blank"
                  rel="noreferrer"
                  title={b.name}
                  className={cn(
                    'flex items-center gap-1 rounded-full border px-1.5 hover:underline',
                    prStyle[prLabel(b.pr)],
                  )}
                >
                  <GitPullRequest className="size-3" />#{b.pr.number} {prLabel(b.pr)}
                </a>
              ) : (
                <a
                  key={b.name}
                  href={`${r.url}/tree/${b.name.split('/').map(encodeURIComponent).join('/')}`}
                  target="_blank"
                  rel="noreferrer"
                  className="flex items-center gap-1 text-muted-foreground hover:underline"
                >
                  <GitBranch className="size-3" />
                  {b.name}
                </a>
              ),
            )}
          </li>
        )
      })}
    </ul>
  )
}
