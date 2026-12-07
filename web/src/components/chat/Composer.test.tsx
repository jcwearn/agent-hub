import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { Composer } from './Composer'
import { MessageList } from './MessageList'

describe('Composer', () => {
  it('sends on Enter and clears', async () => {
    const onSend = vi.fn().mockResolvedValue(undefined)
    render(<Composer busy={false} onSend={onSend} onInterrupt={vi.fn()} />)
    expect(screen.queryByRole('button', { name: 'Interrupt' })).toBeNull()
    const box = screen.getByRole('textbox', { name: 'Message' })
    await userEvent.type(box, 'Fix it{Enter}')
    expect(onSend).toHaveBeenCalledWith('Fix it')
    expect((box as HTMLTextAreaElement).value).toBe('')
  })

  it('while a plan waits, sends feedback to keep planning', async () => {
    const onSend = vi.fn().mockResolvedValue(undefined)
    render(<Composer busy planOpen onSend={onSend} onInterrupt={vi.fn()} />)
    const box = screen.getByRole('textbox', { name: 'Message' }) as HTMLTextAreaElement
    expect(box.placeholder).toBe('Reply to keep planning…')
    expect(screen.queryByRole('button', { name: 'Interrupt and send' })).toBeNull()
    await userEvent.type(box, 'Smaller steps')
    await userEvent.click(screen.getByRole('button', { name: 'Keep planning' }))
    expect(onSend).toHaveBeenCalledWith('Smaller steps')
  })

  it('keeps Shift+Enter as a newline and refuses a blank message', async () => {
    const onSend = vi.fn()
    render(<Composer busy={false} onSend={onSend} onInterrupt={vi.fn()} />)
    const box = screen.getByRole('textbox', { name: 'Message' })
    await userEvent.type(box, '   {Shift>}{Enter}{/Shift}')
    expect(onSend).not.toHaveBeenCalled()
    expect((screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('while a turn runs, queues, interrupts, or interrupts and sends', async () => {
    const calls: string[] = []
    const onSend = vi.fn(async (text: string) => void calls.push(`send ${text}`))
    const onInterrupt = vi.fn(async () => void calls.push('interrupt'))
    render(<Composer busy onSend={onSend} onInterrupt={onInterrupt} />)

    await userEvent.click(screen.getByRole('button', { name: 'Interrupt' }))
    expect(calls).toEqual(['interrupt'])

    const box = screen.getByRole('textbox', { name: 'Message' })
    await userEvent.type(box, 'later')
    await userEvent.click(screen.getByRole('button', { name: 'Queue' }))
    expect(calls).toEqual(['interrupt', 'send later'])

    await userEvent.type(box, 'now')
    await userEvent.click(screen.getByRole('button', { name: 'Interrupt and send' }))
    expect(calls).toEqual(['interrupt', 'send later', 'interrupt', 'send now'])
  })

  it('keeps the text and shows the error when sending fails', async () => {
    const onSend = vi.fn().mockRejectedValue(new Error('every session is busy'))
    render(<Composer busy={false} onSend={onSend} onInterrupt={vi.fn()} />)
    const box = screen.getByRole('textbox', { name: 'Message' })
    await userEvent.type(box, 'hi{Enter}')
    expect(screen.getByRole('alert').textContent).toBe('every session is busy')
    expect((box as HTMLTextAreaElement).value).toBe('hi')
  })
})

describe('MessageList', () => {
  it('shows queued and undelivered messages as such', () => {
    render(
      <MessageList
        threadId={1}
        streaming=""
        items={[
          { kind: 'user', id: 1, text: 'first', createdBy: 'me', state: 'delivered' },
          { kind: 'user', id: 2, text: 'second', createdBy: 'me', state: 'queued' },
          { kind: 'user', id: 3, text: 'third', createdBy: 'me', state: 'failed', reason: 'busy' },
        ]}
      />,
    )
    expect(screen.getAllByText('Queued')).toHaveLength(1)
    expect(screen.getByText('Not delivered: busy')).toBeTruthy()
  })

  it('renders markdown, not raw HTML, and streams live text', () => {
    render(
      <MessageList
        threadId={1}
        streaming="Writ"
        items={[
          {
            kind: 'text',
            key: '1.0',
            text: '**Done** <script>x</script> [docs](https://example.com)',
          },
        ]}
      />,
    )
    expect(screen.getByText('Done').tagName).toBe('STRONG')
    expect(document.querySelector('script')).toBeNull()
    expect(screen.getByRole('link', { name: 'docs' }).getAttribute('target')).toBe('_blank')
    expect(screen.getByText('Writ')).toBeTruthy()
  })

  it('marks a turn the agent started', () => {
    render(
      <MessageList
        threadId={1}
        streaming=""
        items={[{ kind: 'turn', id: 4, startedBy: 'agent' }]}
      />,
    )
    expect(screen.getByText('The agent started this turn on its own.')).toBeTruthy()
  })
})
