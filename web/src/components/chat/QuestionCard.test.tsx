import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { QuestionCard } from './QuestionCard'

afterEach(() => vi.unstubAllGlobals())

const ask = {
  kind: 'permission' as const,
  id: 'q-1',
  toolName: 'AskUserQuestion',
  input: {
    questions: [
      {
        question: 'Which library?',
        header: 'Library',
        options: [
          { label: 'date-fns', description: 'Small', preview: 'import { format } from "date-fns"' },
          { label: 'luxon', description: 'Zones' },
        ],
        multiSelect: false,
      },
      {
        question: 'Which targets?',
        header: 'Targets',
        options: [
          { label: 'web', description: '' },
          { label: 'node', description: '' },
        ],
        multiSelect: true,
      },
    ],
  },
}

function stubFetch() {
  const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const body = (m: ReturnType<typeof stubFetch>) =>
  JSON.parse((m.mock.calls.at(-1) as unknown as [string, RequestInit])[1].body as string)

describe('QuestionCard', () => {
  it('asks one question at a time, then submits from a summary', async () => {
    const fetchMock = stubFetch()
    render(<QuestionCard threadId={3} item={ask} />)
    expect(screen.getByText('Question 1 of 2')).toBeTruthy()
    expect(screen.queryByText('Which targets?')).toBeNull()

    // A single choice moves straight on.
    await userEvent.click(screen.getByRole('radio', { name: /date-fns/ }))
    expect(screen.getByText('Question 2 of 2')).toBeTruthy()

    // Several choices, and Other, take Next.
    const next = screen.getByRole('button', { name: 'Next' }) as HTMLButtonElement
    expect(next.disabled).toBe(true)
    await userEvent.click(screen.getByRole('checkbox', { name: /web/ }))
    await userEvent.type(
      screen.getByRole('textbox', { name: 'Other answer to: Which targets?' }),
      'deno',
    )
    await userEvent.click(next)

    expect(screen.getByText('Your answers')).toBeTruthy()
    expect(screen.getByText('web, deno')).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(fetchMock).toHaveBeenCalledWith('/api/threads/3/permissions/q-1', expect.anything())
    expect(body(fetchMock)).toEqual({
      allow: true,
      answers: { 'Which library?': 'date-fns', 'Which targets?': 'web, deno' },
    })
  })

  it('goes back, and a summary answer reopens its question', async () => {
    render(<QuestionCard threadId={3} item={ask} />)
    await userEvent.click(screen.getByRole('radio', { name: /luxon/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Back' }))
    expect(screen.getByText('Question 1 of 2')).toBeTruthy()
    // The earlier pick is kept.
    expect((screen.getByRole('radio', { name: /luxon/ }) as HTMLInputElement).checked).toBe(true)

    // Kept as it was: Next moves on.
    await userEvent.click(screen.getByRole('button', { name: 'Next' }))
    await userEvent.click(screen.getByRole('checkbox', { name: /node/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Next' }))
    await userEvent.click(
      screen.getByRole('button', { name: 'Change the answer to: Which library?' }),
    )
    expect(screen.getByText('Question 1 of 2')).toBeTruthy()
  })

  it('shows the picked option preview', async () => {
    render(
      <QuestionCard
        threadId={3}
        item={{ ...ask, input: { questions: [ask.input.questions[0]] } }}
      />,
    )
    await userEvent.click(screen.getByRole('radio', { name: /date-fns/ }))
    expect(screen.getByText('import { format } from "date-fns"')).toBeTruthy()
  })

  it('a single-select question takes one answer, Other replacing an option', async () => {
    const fetchMock = stubFetch()
    render(
      <QuestionCard
        threadId={3}
        item={{ ...ask, input: { questions: [ask.input.questions[0]] } }}
      />,
    )
    await userEvent.click(screen.getByRole('radio', { name: /luxon/ }))
    await userEvent.type(
      screen.getByRole('textbox', { name: 'Other answer to: Which library?' }),
      'temporal',
    )
    await userEvent.click(screen.getByRole('button', { name: 'Submit' }))
    expect(body(fetchMock)).toEqual({ allow: true, answers: { 'Which library?': 'temporal' } })
  })

  it('chats about a question, keeping the answers given so far', async () => {
    const fetchMock = stubFetch()
    render(<QuestionCard threadId={3} item={ask} />)
    await userEvent.click(screen.getByRole('radio', { name: /date-fns/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Chat about this' }))
    const b = body(fetchMock)
    expect(b).toMatchObject({ allow: false, answers: { 'Which library?': 'date-fns' } })
    expect(Object.keys(b.answers)).toEqual(['Which library?'])
    expect(b.message).toContain(`Answered (use these and don't ask them again):
- "Which library?" → date-fns
Still open:
- "Which targets?" ← the one they want to discuss`)
  })

  it('chats about the first question with nothing answered', async () => {
    const fetchMock = stubFetch()
    render(<QuestionCard threadId={3} item={ask} />)
    await userEvent.click(screen.getByRole('button', { name: 'Chat about this' }))
    const b = body(fetchMock)
    expect(b.allow).toBe(false)
    expect('answers' in b).toBe(false)
    expect(b.message).not.toContain('Answered')
    expect(b.message).toContain(
      '- "Which library?" ← the one they want to discuss\n- "Which targets?"',
    )
  })

  it('chats about every answer from the summary', async () => {
    const fetchMock = stubFetch()
    render(<QuestionCard threadId={3} item={ask} />)
    await userEvent.click(screen.getByRole('radio', { name: /luxon/ }))
    await userEvent.click(screen.getByRole('checkbox', { name: /node/ }))
    await userEvent.click(screen.getByRole('button', { name: 'Next' }))
    await userEvent.click(screen.getByRole('button', { name: 'Chat about these' }))
    const b = body(fetchMock)
    expect(b).toMatchObject({
      allow: false,
      answers: { 'Which library?': 'luxon', 'Which targets?': 'node' },
    })
    expect(b.message).toMatch(/before confirming/)
    expect(b.message).not.toContain('Still open')
  })

  it('shows partial answers once the user chose to chat', () => {
    render(
      <QuestionCard
        threadId={3}
        item={{
          ...ask,
          decision: { allow: false, by: 'me', answers: { 'Which library?': 'luxon' } },
        }}
      />,
    )
    expect(screen.getByText(/Discussing in the chat/)).toBeTruthy()
    expect(screen.getByText('→ luxon')).toBeTruthy()
    expect(screen.getByText('→ in the chat')).toBeTruthy()
  })

  it('shows the answers once decided', () => {
    render(
      <QuestionCard
        threadId={3}
        item={{
          ...ask,
          decision: { allow: true, by: 'me', answers: { 'Which library?': 'luxon' } },
        }}
      />,
    )
    expect(screen.queryByRole('button')).toBeNull()
    expect(screen.getByText('→ luxon')).toBeTruthy()
  })
})
