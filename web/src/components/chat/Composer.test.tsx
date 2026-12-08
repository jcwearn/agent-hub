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

describe('Composer autocomplete', () => {
  const repos = ['octo/k3s-cluster', 'octo/alert-agent', 'octo/agent-hub', 'other/agent-hub']
  const commands = [
    { name: 'compact', description: 'Clear history, keep a summary' },
    { name: 'k3s-cluster-render', description: 'Render the manifests' },
  ]

  it('completes a repo after @ from the keyboard', async () => {
    const onSend = vi.fn().mockResolvedValue(undefined)
    render(
      <Composer
        busy={false}
        repos={repos}
        commands={commands}
        onSend={onSend}
        onInterrupt={vi.fn()}
      />,
    )
    const box = screen.getByRole('textbox', { name: 'Message' }) as HTMLTextAreaElement
    await userEvent.type(box, 'fix @age')
    const list = screen.getByRole('listbox', { name: 'Repos' })
    const options = screen.getAllByRole('option')
    // A name two owners share is offered as owner/name.
    expect(options.map((o) => o.textContent)).toEqual([
      '@octo/agent-hubocto/agent-hub',
      '@other/agent-hubother/agent-hub',
      '@alert-agentocto/alert-agent',
    ])
    expect(list).toBeTruthy()
    await userEvent.keyboard('{ArrowDown}{ArrowDown}{Enter}')
    expect(box.value).toBe('fix @alert-agent ')
    expect(screen.queryByRole('listbox')).toBeNull()
    expect(onSend).not.toHaveBeenCalled()
    await userEvent.type(box, 'now{Enter}')
    expect(onSend).toHaveBeenCalledWith('fix @alert-agent now')
  })

  it('completes a command at the start by tapping, and not mid-message', async () => {
    render(
      <Composer
        busy={false}
        repos={repos}
        commands={commands}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
      />,
    )
    const box = screen.getByRole('textbox', { name: 'Message' }) as HTMLTextAreaElement
    await userEvent.type(box, '/k3s')
    expect(screen.getByRole('listbox', { name: 'Commands' })).toBeTruthy()
    await userEvent.click(screen.getByRole('option', { name: /k3s-cluster-render/ }))
    expect(box.value).toBe('/k3s-cluster-render ')
    expect(document.activeElement).toBe(box)

    await userEvent.clear(box)
    await userEvent.type(box, 'please /comp')
    expect(screen.queryByRole('listbox')).toBeNull()
  })

  it('closes on Escape and lets Enter send', async () => {
    const onSend = vi.fn().mockResolvedValue(undefined)
    render(<Composer busy={false} repos={repos} onSend={onSend} onInterrupt={vi.fn()} />)
    const box = screen.getByRole('textbox', { name: 'Message' })
    await userEvent.type(box, 'mail @k3s')
    expect(screen.getByRole('listbox')).toBeTruthy()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('listbox')).toBeNull()
    await userEvent.keyboard('{Enter}')
    expect(onSend).toHaveBeenCalledWith('mail @k3s')
  })
})

describe('Composer focus', () => {
  it('says when the box gains and loses focus (the keyboard on a phone)', async () => {
    const onFocusChange = vi.fn()
    render(
      <Composer
        busy={false}
        repos={['octo/app']}
        onFocusChange={onFocusChange}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
      />,
    )
    const box = screen.getByRole('textbox', { name: 'Message' })
    await userEvent.click(box)
    expect(onFocusChange).toHaveBeenLastCalledWith(true)
    // Tapping a suggestion keeps the focus.
    await userEvent.type(box, '@ap')
    await userEvent.click(screen.getByRole('option', { name: /app/ }))
    expect(onFocusChange).toHaveBeenLastCalledWith(true)
    await userEvent.tab()
    expect(onFocusChange).toHaveBeenLastCalledWith(false)
  })
})
