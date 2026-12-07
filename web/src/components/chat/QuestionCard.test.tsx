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
  it('sends answers keyed by question text, multi-select joined and Other typed', async () => {
    const fetchMock = stubFetch()
    render(<QuestionCard threadId={3} item={ask} />)
    const submit = screen.getByRole('button', { name: 'Submit' }) as HTMLButtonElement
    expect(submit.disabled).toBe(true)

    await userEvent.click(screen.getByRole('radio', { name: /date-fns/ }))
    expect(screen.getByText('import { format } from "date-fns"')).toBeTruthy()
    await userEvent.click(screen.getByRole('checkbox', { name: /web/ }))
    await userEvent.type(
      screen.getByRole('textbox', { name: 'Other answer to: Which targets?' }),
      'deno',
    )
    expect(submit.disabled).toBe(false)
    await userEvent.click(submit)
    expect(fetchMock).toHaveBeenCalledWith('/api/threads/3/permissions/q-1', expect.anything())
    expect(body(fetchMock)).toEqual({
      allow: true,
      answers: { 'Which library?': 'date-fns', 'Which targets?': 'web, deno' },
    })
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

  it('can decline so the user replies in chat', async () => {
    const fetchMock = stubFetch()
    render(<QuestionCard threadId={3} item={ask} />)
    await userEvent.click(screen.getByRole('button', { name: 'Reply in chat instead' }))
    expect(body(fetchMock)).toMatchObject({ allow: false })
    expect(body(fetchMock).message).toMatch(/answer in the chat/)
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
