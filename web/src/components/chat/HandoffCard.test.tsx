import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { HandoffCard } from './HandoffCard'

afterEach(() => vi.unstubAllGlobals())

const card = {
  kind: 'handoff' as const,
  id: 'card-1',
  title: 'Apply the CRD',
  why: 'The session cannot reach the cluster.',
  branch: 'agent/crd',
  commands: ['kubectl apply -f crd.yaml'],
  expected: 'customresourcedefinition created',
}

function stubFetch() {
  const fetchMock = vi.fn(async () => new Response(null, { status: 202 }))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const bodyOf = (fetchMock: ReturnType<typeof stubFetch>) =>
  (fetchMock.mock.calls[0] as unknown as [string, RequestInit])[1].body

describe('HandoffCard', () => {
  it('shows the commands on their branch, and copies them', async () => {
    const writeText = vi.fn(async () => {})
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    render(<HandoffCard threadId={7} item={card} />)
    const script = 'git fetch && git switch agent/crd\nkubectl apply -f crd.yaml'
    expect(screen.getByText(/kubectl apply/).textContent).toBe(script)
    await userEvent.click(screen.getByRole('button', { name: 'Copy commands' }))
    expect(writeText).toHaveBeenCalledWith(script)
    expect(screen.getByRole('button', { name: 'Copied' })).toBeTruthy()
  })

  it('answers done', async () => {
    const fetchMock = stubFetch()
    render(<HandoffCard threadId={7} item={card} />)
    await userEvent.click(screen.getByRole('button', { name: 'Done' }))
    expect((fetchMock.mock.calls[0] as unknown as [string])[0]).toBe(
      '/api/threads/7/handoffs/card-1',
    )
    expect(bodyOf(fetchMock)).toBe('{"response":"done"}')
  })

  it('sends pasted output, and needs some', async () => {
    const fetchMock = stubFetch()
    render(<HandoffCard threadId={7} item={card} />)
    await userEvent.click(screen.getByRole('button', { name: 'Done, with output' }))
    const send = screen.getByRole('button', { name: 'Send output' }) as HTMLButtonElement
    expect(send.disabled).toBe(true)
    await userEvent.type(screen.getByRole('textbox', { name: 'Output' }), '  created  ')
    await userEvent.click(send)
    expect(bodyOf(fetchMock)).toBe('{"response":"output","text":"created"}')
  })

  it('declines, with or without a reason', async () => {
    const fetchMock = stubFetch()
    render(<HandoffCard threadId={7} item={card} />)
    await userEvent.click(screen.getByRole('button', { name: 'Decline' }))
    await userEvent.click(screen.getByRole('button', { name: 'Decline' }))
    expect(bodyOf(fetchMock)).toBe('{"response":"declined"}')
  })

  it('shows the answer once it is recorded, with no buttons', () => {
    render(
      <HandoffCard
        threadId={7}
        item={{
          ...card,
          branch: undefined,
          answer: { response: 'declined', text: 'not today', by: 'me' },
        }}
      />,
    )
    expect(screen.getByText('Declined by me: not today')).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Done' })).toBeNull()
    expect(screen.getByText(/kubectl apply/).textContent).toBe('kubectl apply -f crd.yaml')
  })

  it('shows a failure and lets the user try again', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(
        async () =>
          new Response('{"error":"this card has already been answered"}', { status: 409 }),
      ),
    )
    render(<HandoffCard threadId={7} item={card} />)
    await userEvent.click(screen.getByRole('button', { name: 'Done' }))
    expect(screen.getByRole('alert').textContent).toBe('this card has already been answered')
    expect((screen.getByRole('button', { name: 'Done' }) as HTMLButtonElement).disabled).toBe(false)
  })
})
