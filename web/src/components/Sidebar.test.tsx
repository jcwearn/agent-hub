import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { Sidebar } from './Sidebar'

afterEach(() => vi.unstubAllGlobals())

const thread = {
  id: 3,
  title: 'Old experiment',
  mode: 'acceptEdits' as const,
  createdBy: 'me@example.com',
  createdAt: '2026-12-01T00:00:00Z',
  updatedAt: '2026-12-01T00:00:00Z',
  deletedAt: '2026-12-11T00:00:00Z',
  purgeAt: '2026-12-18T00:00:00Z',
}

describe('Sidebar', () => {
  it('folds deleted threads away and restores one', async () => {
    // ReviewList fetches open PRs.
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => Response.json({ prs: [] })),
    )
    const onRestore = vi.fn().mockResolvedValue(undefined)
    render(
      <MemoryRouter>
        <Sidebar
          threads={[]}
          deleted={[thread]}
          onRestore={onRestore}
          user={null}
          creating={false}
          onCreate={vi.fn()}
        />
      </MemoryRouter>,
    )
    expect(screen.queryByText('Old experiment')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Recently deleted (1)' }))
    expect(screen.getByText('Old experiment')).toBeTruthy()
    expect(screen.getByText(/^deleted for good /)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Restore' }))
    expect(onRestore).toHaveBeenCalledWith(3)
  })

  it('shows nothing for no deleted threads', () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => Response.json({ prs: [] })),
    )
    render(
      <MemoryRouter>
        <Sidebar
          threads={[]}
          deleted={[]}
          onRestore={vi.fn()}
          user={null}
          creating={false}
          onCreate={vi.fn()}
        />
      </MemoryRouter>,
    )
    expect(screen.queryByRole('button', { name: /Recently deleted/ })).toBeNull()
  })
})
