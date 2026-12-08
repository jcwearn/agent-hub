import { render, screen } from '@testing-library/react'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { RepoChips } from './RepoChips'

afterEach(() => vi.unstubAllGlobals())

const answer = (body: unknown) => {
  const fetchMock = vi.fn(async () => Response.json(body))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

describe('RepoChips', () => {
  it('shows each repo with its branches and pull requests', async () => {
    answer({
      repos: [
        {
          repo: 'octo/k3s-cluster',
          url: 'https://github.com/octo/k3s-cluster',
          branches: [
            {
              name: 'agent/fix',
              pr: {
                number: 7,
                state: 'open',
                draft: true,
                url: 'https://github.com/octo/k3s-cluster/pull/7',
              },
            },
            { name: 'agent/new#1', pr: null },
          ],
        },
        { repo: 'octo/alert-agent', url: 'https://github.com/octo/alert-agent', branches: [] },
      ],
    })
    render(<RepoChips threadId={3} busy errors={{ 'octo/alert-agent': 'clone failed' }} />)
    const pr = await screen.findByRole('link', { name: '#7 draft' })
    expect(pr.getAttribute('href')).toBe('https://github.com/octo/k3s-cluster/pull/7')
    expect(screen.getByRole('link', { name: 'agent/new#1' }).getAttribute('href')).toBe(
      'https://github.com/octo/k3s-cluster/tree/agent/new%231',
    )
    expect(screen.getByRole('link', { name: 'k3s-cluster' }).getAttribute('href')).toBe(
      'https://github.com/octo/k3s-cluster',
    )
    expect(screen.getByText('not checked out')).toBeTruthy()
  })

  it('shows nothing without repos, and refetches when a turn ends', async () => {
    const fetchMock = answer({ repos: [] })
    const { rerender, container } = render(<RepoChips threadId={3} busy={false} />)
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(1))
    expect(container.innerHTML).toBe('')
    expect(fetchMock.mock.calls[0]).toEqual(['/api/threads/3/repos', expect.anything()])
    rerender(<RepoChips threadId={3} busy />)
    rerender(<RepoChips threadId={3} busy={false} />)
    await vi.waitFor(() => expect(fetchMock).toHaveBeenCalledTimes(2))
  })
})
