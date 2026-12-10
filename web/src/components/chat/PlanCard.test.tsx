import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PlanCard } from './PlanCard'

afterEach(() => vi.unstubAllGlobals())

const plan = {
  kind: 'permission' as const,
  id: 'plan-1',
  toolName: 'ExitPlanMode',
  input: { plan: '# Add a README\n\n1. Write it' },
}

function stubFetch() {
  const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetchMock)
  return () =>
    JSON.parse((fetchMock.mock.calls.at(-1) as unknown as [string, RequestInit])[1].body as string)
}

describe('PlanCard', () => {
  it('renders the plan as markdown', () => {
    render(<PlanCard threadId={3} item={plan} />)
    expect(screen.getByRole('heading', { name: 'Add a README' })).toBeTruthy()
  })

  it('leads with approving in auto mode', () => {
    render(<PlanCard threadId={3} item={plan} />)
    expect(screen.getAllByRole('button')[0]?.textContent).toBe('Approve in auto mode')
  })

  it('approves into accept-edits, auto or the default mode', async () => {
    const body = stubFetch()
    const { unmount } = render(<PlanCard threadId={3} item={plan} />)
    await userEvent.click(screen.getByRole('button', { name: 'Approve and auto-accept edits' }))
    expect(body()).toEqual({ allow: true, mode: 'acceptEdits' })
    unmount()
    const auto = render(<PlanCard threadId={3} item={plan} />)
    await userEvent.click(screen.getByRole('button', { name: 'Approve in auto mode' }))
    expect(body()).toEqual({ allow: true, mode: 'auto' })
    auto.unmount()
    render(<PlanCard threadId={3} item={plan} />)
    await userEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(body()).toEqual({ allow: true, mode: 'default' })
  })

  it('keeps planning with the feedback', async () => {
    const body = stubFetch()
    render(<PlanCard threadId={3} item={plan} />)
    await userEvent.click(screen.getByRole('button', { name: 'Keep planning' }))
    await userEvent.type(
      screen.getByRole('textbox', { name: 'What should change?' }),
      'Split step 1',
    )
    await userEvent.click(screen.getByRole('button', { name: 'Send feedback' }))
    expect(body()).toEqual({ allow: false, message: 'Split step 1' })
  })

  it('shows how it was decided', () => {
    const { rerender } = render(
      <PlanCard
        threadId={3}
        item={{ ...plan, decision: { allow: true, by: 'me', mode: 'acceptEdits' } }}
      />,
    )
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.getByText('Plan approved, auto-accepting edits (me)')).toBeTruthy()
    rerender(
      <PlanCard
        threadId={3}
        item={{ ...plan, decision: { allow: true, by: 'me', mode: 'auto' } }}
      />,
    )
    expect(screen.getByText('Plan approved, in auto mode (me)')).toBeTruthy()
    rerender(
      <PlanCard
        threadId={3}
        item={{ ...plan, decision: { allow: false, by: 'me', message: 'No' } }}
      />,
    )
    expect(screen.getByText('Kept planning: No (me)')).toBeTruthy()
  })

  it('clips a long plan, with Show all', async () => {
    const long = Array.from({ length: 30 }, (_, i) => `- step ${i}`).join('\n')
    render(<PlanCard threadId={3} item={{ ...plan, input: { plan: long } }} />)
    const toggle = screen.getByRole('button', { name: 'Show all' })
    expect(toggle.getAttribute('aria-expanded')).toBe('false')
    await userEvent.click(toggle)
    expect(screen.getByRole('button', { name: 'Show less' })).toBeTruthy()
  })

  it('shows a short plan whole', () => {
    render(<PlanCard threadId={3} item={plan} />)
    expect(screen.queryByRole('button', { name: 'Show all' })).toBeNull()
  })
})
