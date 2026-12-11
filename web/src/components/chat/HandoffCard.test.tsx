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

  describe('merge card', () => {
    const merge = {
      kind: 'handoff' as const,
      id: 'm-1',
      cardKind: 'merge' as const,
      repo: 'octo/app',
      title: 'Merge the pull request from agent/fix',
      why: 'https://github.com/octo/app/pull/3',
      branch: 'agent/fix',
      commands: [],
      expected: 'The pull request is merged on GitHub.',
    }

    it('answers merged with one click, and links the pull request', async () => {
      const fetchMock = stubFetch()
      render(<HandoffCard threadId={7} item={merge} />)
      expect(screen.getByRole('link').getAttribute('href')).toBe(merge.why)
      expect(screen.queryByRole('button', { name: 'Copy commands' })).toBeNull()
      await userEvent.click(screen.getByRole('button', { name: 'Merged' }))
      expect((fetchMock.mock.calls[0] as unknown as [string])[0]).toBe(
        '/api/threads/7/handoffs/m-1',
      )
      expect(bodyOf(fetchMock)).toBe('{"response":"done"}')
    })

    it('shows the refusal when GitHub does not show it merged, and stays open', async () => {
      vi.stubGlobal(
        'fetch',
        vi.fn(async () => new Response('{"error":"not merged into main yet"}', { status: 409 })),
      )
      render(<HandoffCard threadId={7} item={merge} />)
      await userEvent.click(screen.getByRole('button', { name: 'Merged' }))
      expect(screen.getByRole('alert').textContent).toBe('not merged into main yet')
      expect((screen.getByRole('button', { name: 'Merged' }) as HTMLButtonElement).disabled).toBe(
        false,
      )
    })

    it('answers not yet with a reason', async () => {
      const fetchMock = stubFetch()
      render(<HandoffCard threadId={7} item={merge} />)
      await userEvent.click(screen.getByRole('button', { name: 'Not yet' }))
      await userEvent.type(screen.getByLabelText('Reason'), 'CI is red')
      await userEvent.click(screen.getByRole('button', { name: 'Send' }))
      expect(bodyOf(fetchMock)).toBe('{"response":"declined","text":"CI is red"}')
    })

    it('shows a URL that is not a GitHub pull request as text', () => {
      render(<HandoffCard threadId={7} item={{ ...merge, why: 'https://example.test/pull/3' }} />)
      expect(screen.queryByRole('link')).toBeNull()
    })

    it('shows the answer when decided', () => {
      render(
        <HandoffCard threadId={7} item={{ ...merge, answer: { response: 'done', by: 'me' } }} />,
      )
      expect(screen.getByText('Merged by me')).toBeTruthy()
      expect(screen.queryByRole('button', { name: 'Merged' })).toBeNull()
    })
  })
})
