import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { SessionHeader, SessionSettings } from './SessionBar'

const none = { cacheRead: 0, cacheWrite: 0 }

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('SessionSettings', () => {
  it('shows the mode and changes it', async () => {
    const onMode = vi.fn().mockResolvedValue(undefined)
    render(<SessionSettings model="" mode="acceptEdits" onModel={vi.fn()} onMode={onMode} />)
    const picker = screen.getByRole('combobox', { name: 'Permission mode' }) as HTMLSelectElement
    expect(picker.value).toBe('acceptEdits')
    await userEvent.selectOptions(picker, 'plan')
    expect(onMode).toHaveBeenCalledWith('plan')
    await userEvent.selectOptions(picker, 'auto')
    expect(onMode).toHaveBeenCalledWith('auto')
  })

  it('changes the model, and shows a failure', async () => {
    const onModel = vi.fn().mockRejectedValue(new Error('no such model'))
    render(<SessionSettings model="" mode="default" onModel={onModel} onMode={vi.fn()} />)
    await userEvent.selectOptions(
      screen.getByRole('combobox', { name: 'Model' }),
      'claude-opus-5-5',
    )
    expect(onModel).toHaveBeenCalledWith('claude-opus-5-5')
    expect((await screen.findByRole('alert')).textContent).toBe('no such model')
  })
})

describe('SessionHeader', () => {
  it('names the state even where only the dot shows', () => {
    render(<SessionHeader session="running" rateLimits={{}} usage={none} onStop={vi.fn()} />)
    expect(screen.getByText('Working')).toBeTruthy()
  })

  it('stops the session from the menu, which then closes', async () => {
    const onStop = vi.fn().mockResolvedValue(undefined)
    render(<SessionHeader session="running" rateLimits={{}} usage={none} onStop={onStop} />)
    expect(screen.queryByRole('menu')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'More' }))
    await userEvent.click(screen.getByRole('menuitem', { name: 'Stop session' }))
    expect(onStop).toHaveBeenCalled()
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('starts a new session from the menu, only while one is live', async () => {
    const onNewSession = vi.fn().mockResolvedValue(undefined)
    const { rerender } = render(
      <SessionHeader
        session="stopped"
        rateLimits={{}}
        usage={none}
        onStop={vi.fn()}
        onNewSession={onNewSession}
      />,
    )
    await userEvent.click(screen.getByRole('button', { name: 'More' }))
    expect(screen.queryByRole('menuitem', { name: 'New session' })).toBeNull()
    await userEvent.keyboard('{Escape}')
    rerender(
      <SessionHeader
        session="idle"
        rateLimits={{}}
        usage={none}
        onStop={vi.fn()}
        onNewSession={onNewSession}
      />,
    )
    await userEvent.click(screen.getByRole('button', { name: 'More' }))
    await userEvent.click(screen.getByRole('menuitem', { name: 'New session' }))
    expect(onNewSession).toHaveBeenCalled()
  })

  it('works from the keyboard, and returns focus to the button', async () => {
    const onStop = vi.fn().mockResolvedValue(undefined)
    render(<SessionHeader session="running" rateLimits={{}} usage={none} onStop={onStop} />)
    const more = screen.getByRole('button', { name: 'More' })
    more.focus()
    await userEvent.keyboard('{Enter}')
    await userEvent.keyboard('{ArrowDown}{Enter}')
    expect(onStop).toHaveBeenCalled()
    expect(document.activeElement).toBe(more)
  })

  it('shows context and plan in the pill, details on click, and closes on Escape', async () => {
    render(
      <SessionHeader
        session="idle"
        usage={{ context: 50_000, window: 200_000, cost: 1.234, cacheRead: 900, cacheWrite: 40 }}
        rateLimits={{
          five_hour: { type: 'five_hour', status: 'allowed', utilization: 0.34, resetsAt: 1 },
          seven_day: { type: 'seven_day', status: 'allowed', utilization: 0.61 },
        }}
        onStop={vi.fn()}
      />,
    )
    const pill = screen.getByRole('button', { name: 'Context 25%, plan 61%' })
    await userEvent.click(pill)
    expect(screen.getByText('34%')).toBeTruthy()
    expect(screen.getByText('$1.23')).toBeTruthy()
    expect(screen.getByText(/50,000 \/ 200,000/)).toBeTruthy()
    expect(screen.getByText(/^resets /)).toBeTruthy()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('shows plan usage from the credential proxy over rate_limit_events', async () => {
    const fetchMock = vi.fn(
      async () =>
        new Response(
          JSON.stringify({
            windows: [
              {
                type: 'five_hour',
                status: 'allowed',
                utilization: 0.42,
                resetsAt: 1_765_400_000_000,
              },
              { type: 'seven_day', status: 'allowed', utilization: 0.07 },
            ],
          }),
          { headers: { 'Content-Type': 'application/json' } },
        ),
    )
    vi.stubGlobal('fetch', fetchMock)
    render(
      <SessionHeader
        session="running"
        usage={{ context: 51_917, cacheRead: 0, cacheWrite: 0 }}
        rateLimits={{ five_hour: { type: 'five_hour', status: 'allowed', utilization: 0.9 } }}
        onStop={vi.fn()}
      />,
    )
    const pill = await screen.findByRole('button', { name: 'Context —, plan 42%' })
    expect(fetchMock).toHaveBeenCalledWith('/api/usage/plan', expect.anything())
    await userEvent.click(pill)
    expect(screen.getByText('7%')).toBeTruthy()
    expect(screen.getByText(/once a turn ends/)).toBeTruthy()
  })

  it('deletes the thread only after the user confirms', async () => {
    const onDelete = vi.fn().mockResolvedValue(undefined)
    const confirm = vi.fn().mockReturnValueOnce(false).mockReturnValueOnce(true)
    vi.stubGlobal('confirm', confirm)
    render(
      <SessionHeader
        session="idle"
        rateLimits={{}}
        usage={none}
        onStop={vi.fn()}
        onDelete={onDelete}
      />,
    )
    const remove = async () => {
      await userEvent.click(screen.getByRole('button', { name: 'More' }))
      await userEvent.click(screen.getByRole('menuitem', { name: 'Delete thread' }))
    }
    await remove()
    expect(onDelete).not.toHaveBeenCalled()
    await remove()
    expect(confirm).toHaveBeenCalledTimes(2)
    expect(onDelete).toHaveBeenCalledOnce()
  })

  it('opens the files panel', async () => {
    const onFiles = vi.fn()
    render(
      <SessionHeader
        session="idle"
        rateLimits={{}}
        usage={none}
        onStop={vi.fn()}
        onFiles={onFiles}
      />,
    )
    await userEvent.click(screen.getByRole('button', { name: 'Files' }))
    expect(onFiles).toHaveBeenCalled()
  })
})
