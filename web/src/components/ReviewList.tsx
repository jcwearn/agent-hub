import { useEffect, useState } from 'react'
import { NavLink } from 'react-router'
import { GitPullRequest } from 'lucide-react'

import { openPRs, type OpenPR } from '@/lib/api'

/** How often the list is fetched again while the page is open. */
const REFRESH_MS = 60_000

/**
 * The agents' open pull requests that are ready for review (drafts are left
 * out), each linking to GitHub and to the thread that opened it. Fetched when
 * it mounts, every minute and when the window regains focus. Hidden when
 * nothing is waiting.
 */
export function ReviewList({ onNavigate }: { onNavigate?: () => void }) {
  const [prs, setPrs] = useState<OpenPR[]>([])

  useEffect(() => {
    let live = true
    const load = () =>
      openPRs()
        .then((all) => live && setPrs(all.filter((p) => !p.draft)))
        .catch(() => {})
    load()
    const timer = setInterval(load, REFRESH_MS)
    window.addEventListener('focus', load)
    return () => {
      live = false
      clearInterval(timer)
      window.removeEventListener('focus', load)
    }
  }, [])

  if (prs.length === 0) return null
  return (
    <section aria-label="To review" className="mb-3">
      <h2 className="flex items-center gap-1.5 px-2 pt-1 pb-1 text-xs font-medium text-muted-foreground">
        To review
        <span className="rounded-full bg-green-600/15 px-1.5 text-[11px] text-green-700 tabular-nums dark:text-green-400">
          {prs.length}
        </span>
      </h2>
      <ul className="space-y-0.5">
        {prs.map((p) => (
          <li key={p.url} className="rounded-md px-2 py-1.5 hover:bg-accent">
            <a
              href={p.url}
              target="_blank"
              rel="noreferrer"
              className="flex items-start gap-1.5 text-sm"
            >
              <GitPullRequest className="mt-0.5 size-3.5 shrink-0 text-green-700 dark:text-green-400" />
              <span className="min-w-0 truncate">
                #{p.number} {p.title || p.branch}
              </span>
            </a>
            <div className="flex gap-2 pl-5 text-xs text-muted-foreground">
              <span className="shrink-0">{p.repo.split('/').pop()}</span>
              <NavLink
                to={`/t/${p.threadId}`}
                onClick={onNavigate}
                className="min-w-0 truncate underline-offset-2 hover:underline"
              >
                {p.threadTitle}
              </NavLink>
            </div>
          </li>
        ))}
      </ul>
    </section>
  )
}
