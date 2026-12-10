import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { ResumeNotice } from './ResumeNotice'

afterEach(() => vi.unstubAllGlobals())

const item = (known: boolean, attempt = 1) => ({
  kind: 'resume' as const,
  key: 9,
  at: '2026-12-10T21:05:00Z',
  attempt,
  known,
})

describe('ResumeNotice', () => {
  it('says when the thread resumes, and hedges a guessed time', () => {
    const { unmount } = render(<ResumeNotice threadId={3} item={item(true)} />)
    expect(screen.getByRole('status').textContent).toMatch(/^Resumes automatically at \d/)
    unmount()
    render(<ResumeNotice threadId={3} item={item(false, 2)} />)
    expect(screen.getByRole('status').textContent).toMatch(/at about .*\(attempt 2\)/)
  })

  it('resumes now or cancels', async () => {
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)
    const { unmount } = render(<ResumeNotice threadId={3} item={item(true)} />)
    await userEvent.click(screen.getByRole('button', { name: 'Resume now' }))
    expect(fetchMock.mock.calls.at(-1)).toEqual([
      '/api/threads/3/resume',
      expect.objectContaining({ method: 'POST' }),
    ])
    unmount()
    render(<ResumeNotice threadId={3} item={item(true)} />)
    await userEvent.click(screen.getByRole('button', { name: "Don't resume" }))
    expect(fetchMock.mock.calls.at(-1)).toEqual([
      '/api/threads/3/resume',
      expect.objectContaining({ method: 'DELETE' }),
    ])
  })
})
