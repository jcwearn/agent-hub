import { fireEvent, render, screen, waitFor } from '@testing-library/react'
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
    expect(onSend).toHaveBeenCalledWith('Fix it', [])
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
    expect(onSend).toHaveBeenCalledWith('Smaller steps', [])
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
          {
            kind: 'user',
            id: 1,
            text: 'first',
            createdBy: 'me',
            state: 'delivered',
            attachments: [],
          },
          {
            kind: 'user',
            id: 2,
            text: 'second',
            createdBy: 'me',
            state: 'queued',
            attachments: [],
          },
          {
            kind: 'user',
            id: 3,
            text: 'third',
            createdBy: 'me',
            state: 'failed',
            reason: 'busy',
            attachments: [],
          },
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
    expect(onSend).toHaveBeenCalledWith('fix @alert-agent now', [])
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

  it('cycles the mode on Shift+Tab, even with suggestions open', async () => {
    const onCycleMode = vi.fn().mockResolvedValue(undefined)
    const onSend = vi.fn()
    render(
      <Composer
        busy={false}
        commands={commands}
        onSend={onSend}
        onInterrupt={vi.fn()}
        onCycleMode={onCycleMode}
      />,
    )
    const box = screen.getByRole('textbox', { name: 'Message' }) as HTMLTextAreaElement
    await userEvent.type(box, '/k3s')
    await userEvent.keyboard('{Shift>}{Tab}{/Shift}')
    expect(onCycleMode).toHaveBeenCalledTimes(1)
    expect(box.value).toBe('/k3s')
    expect(document.activeElement).toBe(box)
    expect(onSend).not.toHaveBeenCalled()
  })

  it('shows a failed mode change', async () => {
    const onCycleMode = vi.fn().mockRejectedValue(new Error('no session'))
    render(
      <Composer busy={false} onSend={vi.fn()} onInterrupt={vi.fn()} onCycleMode={onCycleMode} />,
    )
    await userEvent.click(screen.getByRole('textbox', { name: 'Message' }))
    await userEvent.keyboard('{Shift>}{Tab}{/Shift}')
    expect((await screen.findByRole('alert')).textContent).toBe('no session')
  })

  it('cycles the mode on Shift+Tab with nothing focused', async () => {
    const onCycleMode = vi.fn().mockResolvedValue(undefined)
    render(
      <Composer busy={false} onSend={vi.fn()} onInterrupt={vi.fn()} onCycleMode={onCycleMode} />,
    )
    expect(document.activeElement).toBe(document.body)
    await userEvent.keyboard('{Shift>}{Tab}{/Shift}')
    expect(onCycleMode).toHaveBeenCalledTimes(1)
  })

  it('leaves Shift+Tab alone in other fields and in dialogs', async () => {
    const onCycleMode = vi.fn().mockResolvedValue(undefined)
    render(
      <>
        <input aria-label="Other field" />
        <div role="dialog">
          <button>In a dialog</button>
        </div>
        <Composer busy={false} onSend={vi.fn()} onInterrupt={vi.fn()} onCycleMode={onCycleMode} />
      </>,
    )
    for (const el of [
      screen.getByRole('textbox', { name: 'Other field' }),
      screen.getByRole('button', { name: 'In a dialog' }),
    ]) {
      el.focus()
      await userEvent.keyboard('{Shift>}{Tab}{/Shift}')
    }
    expect(onCycleMode).not.toHaveBeenCalled()
  })

  it('leaves Shift+Tab to move focus without onCycleMode', async () => {
    render(<Composer busy={false} onSend={vi.fn()} onInterrupt={vi.fn()} />)
    const box = screen.getByRole('textbox', { name: 'Message' })
    await userEvent.click(box)
    await userEvent.keyboard('{Shift>}{Tab}{/Shift}')
    expect(document.activeElement).not.toBe(box)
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
    expect(onSend).toHaveBeenCalledWith('mail @k3s', [])
  })
})

describe('Composer layout', () => {
  // jsdom lays nothing out, so the content's height is faked.
  const contentHeight = (px: number) =>
    vi.spyOn(HTMLTextAreaElement.prototype, 'scrollHeight', 'get').mockReturnValue(px)

  it('grows with its text, then scrolls past 40% of the window', async () => {
    window.innerHeight = 1000
    const height = contentHeight(120)
    render(<Composer busy={false} onSend={vi.fn()} onInterrupt={vi.fn()} />)
    const box = screen.getByRole('textbox', { name: 'Message' }) as HTMLTextAreaElement
    await userEvent.type(box, 'a')
    expect(box.style.height).toBe('120px')
    expect(box.style.overflowY).toBe('hidden')

    height.mockReturnValue(900)
    await userEvent.type(box, 'b')
    expect(box.style.height).toBe('400px')
    expect(box.style.overflowY).toBe('auto')
    height.mockRestore()
  })

  it('shows Stop instead of Send while the agent works, and Queue once there is text', async () => {
    render(<Composer busy onSend={vi.fn()} onInterrupt={vi.fn()} />)
    expect(screen.getByRole('button', { name: 'Interrupt' })).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Queue' })).toBeNull()
    await userEvent.type(screen.getByRole('textbox', { name: 'Message' }), 'next')
    expect(screen.getByRole('button', { name: 'Queue' })).toBeTruthy()
    expect(screen.getByRole('button', { name: 'Interrupt' })).toBeTruthy()
  })

  it('shows the footer under the box', () => {
    render(
      <Composer
        busy={false}
        footer={<span>settings</span>}
        onSend={vi.fn()}
        onInterrupt={vi.fn()}
      />,
    )
    expect(screen.getByText('settings')).toBeTruthy()
  })
})

describe('Composer attachments', () => {
  const uploaded = (id: number, name: string, mediaType = 'text/plain') => ({
    id,
    name,
    mediaType,
    size: 3,
  })

  it('uploads picked files and sends their ids, even with no text', async () => {
    let finish!: () => void
    const onUpload = vi.fn(
      (f: File) =>
        new Promise<ReturnType<typeof uploaded>>((resolve) => {
          finish = () => resolve(uploaded(7, f.name))
        }),
    )
    const onSend = vi.fn().mockResolvedValue(undefined)
    render(<Composer busy={false} onUpload={onUpload} onSend={onSend} onInterrupt={vi.fn()} />)
    await userEvent.upload(
      screen.getByLabelText('Attach files', { selector: 'input' }),
      new File(['log'], 'build.log', { type: 'text/plain' }),
    )
    expect(onUpload).toHaveBeenCalledOnce()
    expect(screen.getByLabelText('Uploading')).toBeTruthy()
    // Sending waits for the upload.
    expect((screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement).disabled).toBe(true)
    finish()
    await waitFor(() =>
      expect((screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement).disabled).toBe(
        false,
      ),
    )
    await userEvent.click(screen.getByRole('button', { name: 'Send' }))
    expect(onSend).toHaveBeenCalledWith('', [7])
    expect(screen.queryByRole('list', { name: 'Attachments' })).toBeNull()
  })

  it('takes pasted and dropped files, and a removed one is not sent', async () => {
    let n = 0
    const onUpload = vi.fn(async (f: File) => uploaded(++n, f.name))
    const onSend = vi.fn().mockResolvedValue(undefined)
    render(<Composer busy={false} onUpload={onUpload} onSend={onSend} onInterrupt={vi.fn()} />)
    const box = screen.getByRole('textbox', { name: 'Message' })
    fireEvent.paste(box, {
      clipboardData: { files: [new File(['a'], 'a.txt')] },
    })
    fireEvent.drop(box.parentElement!.parentElement!, {
      dataTransfer: { files: [new File(['b'], 'b.txt')], types: ['Files'] },
    })
    await waitFor(() => expect(onUpload).toHaveBeenCalledTimes(2))
    await userEvent.click(await screen.findByRole('button', { name: 'Remove a.txt' }))
    await userEvent.type(box, 'see{Enter}')
    expect(onSend).toHaveBeenCalledWith('see', [2])
  })

  it('refuses a file over the cap, or past five, without uploading it', async () => {
    const onUpload = vi.fn(async (f: File) => uploaded(1, f.name))
    render(<Composer busy={false} onUpload={onUpload} onSend={vi.fn()} onInterrupt={vi.fn()} />)
    const big = new File(['x'], 'big.bin')
    Object.defineProperty(big, 'size', { value: 10 * 1024 * 1024 + 1 })
    const many = Array.from({ length: 6 }, (_, i) => new File(['x'], `f${i}.txt`))
    await userEvent.upload(screen.getByLabelText('Attach files', { selector: 'input' }), [
      big,
      ...many,
    ])
    expect(screen.getByText('bigger than 10 MB')).toBeTruthy()
    expect(screen.getByText('at most 5 files a message')).toBeTruthy()
    expect(onUpload).toHaveBeenCalledTimes(5)
  })

  it('shows an upload error on the chip', async () => {
    const onUpload = vi.fn().mockRejectedValue(new Error('a file can be at most 10 MB'))
    render(<Composer busy={false} onUpload={onUpload} onSend={vi.fn()} onInterrupt={vi.fn()} />)
    await userEvent.upload(
      screen.getByLabelText('Attach files', { selector: 'input' }),
      new File(['x'], 'x.txt'),
    )
    expect(await screen.findByText('a file can be at most 10 MB')).toBeTruthy()
    expect((screen.getByRole('button', { name: 'Send' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('has no attach button while a plan waits', () => {
    render(
      <Composer busy={false} planOpen onUpload={vi.fn()} onSend={vi.fn()} onInterrupt={vi.fn()} />,
    )
    expect(screen.queryByRole('button', { name: 'Attach files' })).toBeNull()
  })
})

describe('MessageList attachments', () => {
  it('shows images as thumbnails and other files as links', () => {
    render(
      <MessageList
        threadId={4}
        streaming=""
        items={[
          {
            kind: 'user',
            id: 1,
            text: '',
            createdBy: 'me',
            state: 'delivered',
            attachments: [
              { id: 7, name: 'shot.png', mediaType: 'image/png', size: 3 },
              { id: 8, name: 'build.log', mediaType: 'text/plain', size: 3 },
            ],
          },
        ]}
      />,
    )
    expect(screen.getByRole('img', { name: 'shot.png' }).getAttribute('src')).toBe(
      '/api/threads/4/attachments/7',
    )
    expect(screen.getByRole('link', { name: 'build.log' }).getAttribute('href')).toBe(
      '/api/threads/4/attachments/8',
    )
  })
})
