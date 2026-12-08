import { render, screen } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import type { Item } from '@/lib/transcript'
import { MessageList } from './MessageList'

describe('MessageList', () => {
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
})
