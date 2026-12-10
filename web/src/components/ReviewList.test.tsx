import { render, screen } from '@testing-library/react'
import { MemoryRouter } from 'react-router'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ReviewList } from './ReviewList'

afterEach(() => vi.unstubAllGlobals())

const answer = (body: unknown) => {
  const fetchMock = vi.fn(async () => Response.json(body))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const pr = (number: number, draft = false) => ({
  number,
  title: `Change ${number}`,
  state: 'open',
  draft,
  url: `https://github.com/octo/app/pull/${number}`,
  repo: 'octo/app',
  branch: `agent/feat/${number}`,
  threadId: 4,
  threadTitle: 'Retries',
})

describe('ReviewList', () => {
  it('lists open PRs ready for review, linking to GitHub and the thread', async () => {
    const fetchMock = answer({ prs: [pr(9), pr(10, true)] })
    render(
      <MemoryRouter>
        <ReviewList />
      </MemoryRouter>,
    )
    const link = await screen.findByRole('link', { name: '#9 Change 9' })
    expect(link.getAttribute('href')).toBe('https://github.com/octo/app/pull/9')
    expect(screen.getByRole('link', { name: 'Retries' }).getAttribute('href')).toBe('/t/4')
    expect(screen.queryByText(/Change 10/)).toBeNull()
    expect(screen.getByRole('region', { name: 'To review' }).textContent).toContain('1')
    expect(fetchMock.mock.calls[0]).toEqual(['/api/prs', expect.anything()])
  })

  it('shows nothing when no PR is waiting, and refetches on focus', async () => {
    const fetchMock = answer({ prs: [pr(3, true)] })
    const { container } = render(
      <MemoryRouter>
        <ReviewList />
      </MemoryRouter>,
    )
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    expect(container.innerHTML).toBe('')
    window.dispatchEvent(new Event('focus'))
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
  })
})
