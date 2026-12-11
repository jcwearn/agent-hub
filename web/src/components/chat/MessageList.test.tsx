import { render, screen } from '@testing-library/react'
import { describe, expect, it, vi } from 'vitest'
import type { Item } from '@/lib/transcript'
import { MessageList } from './MessageList'
import { elapsed, group } from './steps'

describe('MessageList', () => {
  it('marks where a new session starts', () => {
    const items: Item[] = [
      { kind: 'text', key: 'a', text: 'Done.' },
      { kind: 'session', key: 9, state: 'new' },
    ]
    render(<MessageList threadId={1} items={items} streaming="" />)
    expect(screen.getByRole('separator', { name: 'New session' })).toBeTruthy()
    expect(screen.queryByText(/The next message starts a new one/)).toBeNull()
  })

  it("shows a handoff as its card only, without the tool's own call", () => {
    const items: Item[] = [
      {
        kind: 'tool',
        id: 't1',
        name: 'mcp__agent-hub__request_user_action',
        input: { title: 'x' },
      },
      {
        kind: 'handoff',
        id: 'h1',
        title: 'Apply the CRD',
        why: 'no access',
        commands: [],
        expected: 'created',
      },
      { kind: 'tool', id: 't2', name: 'Bash', input: { command: 'ls' } },
    ]
    render(<MessageList threadId={1} items={items} streaming="" />)
    expect(screen.getAllByRole('listitem')).toHaveLength(2)
    expect(screen.queryByText(/request_user_action/)).toBeNull()
    expect(screen.getByRole('region', { name: 'Handoff: Apply the CRD' })).toBeTruthy()
  })

  it("hides request_secret's call once it raised a card, but not a refusal", () => {
    const call = (id: string, isError: boolean): Item => ({
      kind: 'tool',
      id,
      name: 'mcp__agent-hub__request_secret',
      input: {},
      result: { text: isError ? 'refused: not your branch' : 'Secret card s1', isError },
    })
    render(<MessageList threadId={1} items={[call('t1', false), call('t2', true)]} streaming="" />)
    expect(screen.getAllByRole('listitem')).toHaveLength(1)
  })
})

const tool = (id: string, result?: { text: string; isError: boolean }): Item => ({
  kind: 'tool',
  id,
  name: 'Bash',
  input: { command: `echo ${id}` },
  result,
})
const ok = { text: 'ok', isError: false }
const text = (key: string): Item => ({ kind: 'text', key, text: key })

describe('group', () => {
  it('folds runs of two or more tool calls, and leaves a lone call alone', () => {
    const rows = group([text('a'), tool('1', ok), tool('2', ok), text('b'), tool('3', ok)])
    expect(rows.map((r) => r.kind)).toEqual(['text', 'steps', 'text', 'tool'])
    const steps = rows[1]
    expect(steps.kind === 'steps' && steps.tools.map((t) => t.id)).toEqual(['1', '2'])
  })
})

describe('folded steps', () => {
  it('names the count and the latest call, and opens to each card', () => {
    render(<MessageList threadId={1} items={[tool('1', ok), tool('2', ok)]} streaming="" />)
    const details = screen.getByText('Ran 2 steps').closest('details')!
    expect(details.open).toBe(false)
    expect(details.querySelector('summary')!.textContent).toContain('echo 2')
    expect(details.querySelectorAll('ol > li')).toHaveLength(2)
  })

  it('says which step is running', () => {
    render(<MessageList threadId={1} items={[tool('1', ok), tool('2')]} streaming="" />)
    expect(screen.getByText('Running step 2')).toBeTruthy()
  })

  it('stays open and marked when a step failed', () => {
    render(
      <MessageList
        threadId={1}
        items={[tool('1', { text: 'boom', isError: true }), tool('2', ok)]}
        streaming=""
      />,
    )
    expect(screen.getByText('Ran 2 steps').closest('details')!.open).toBe(true)
    expect(screen.getByLabelText('A step failed')).toBeTruthy()
  })
})

describe('working row', () => {
  it('shows the activity and the time since the turn started', () => {
    vi.useFakeTimers({ now: Date.parse('2026-12-08T12:01:05Z') })
    render(
      <MessageList
        threadId={1}
        items={[]}
        streaming=""
        working={{ activity: 'Running a command', since: '2026-12-08T12:00:00Z' }}
      />,
    )
    const row = screen.getByRole('status')
    expect(row.getAttribute('aria-label')).toBe('Working: Running a command')
    expect(row.textContent).toContain('1:05')
    vi.useRealTimers()
  })

  it('marks only waiting on the user in the attention colour', () => {
    const dots = (activity: string) => {
      const { container, unmount } = render(
        <MessageList threadId={1} items={[]} streaming="" working={{ activity }} />,
      )
      const html = container.innerHTML
      unmount()
      return html
    }
    expect(dots('Waiting for you')).toContain('bg-attention')
    expect(dots('Thinking')).not.toContain('bg-attention')
  })

  it('is absent when no turn runs', () => {
    render(<MessageList threadId={1} items={[]} streaming="" />)
    expect(screen.queryByRole('status')).toBeNull()
  })

  it('formats the elapsed time', () => {
    expect(elapsed(42)).toBe('0:42')
    expect(elapsed(185)).toBe('3:05')
    expect(elapsed(3729)).toBe('1:02:09')
  })
})
