import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { SessionHeader, SessionSettings } from './SessionBar'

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
    render(<SessionHeader session="running" rateLimits={{}} onStop={vi.fn()} />)
    expect(screen.getByText('Working')).toBeTruthy()
  })

  it('stops the session from the menu, which then closes', async () => {
    const onStop = vi.fn().mockResolvedValue(undefined)
    render(<SessionHeader session="running" rateLimits={{}} onStop={onStop} />)
    expect(screen.queryByRole('menu')).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'More' }))
    await userEvent.click(screen.getByRole('menuitem', { name: 'Stop session' }))
    expect(onStop).toHaveBeenCalled()
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('works from the keyboard, and returns focus to the button', async () => {
    const onStop = vi.fn().mockResolvedValue(undefined)
    render(<SessionHeader session="running" rateLimits={{}} onStop={onStop} />)
    const more = screen.getByRole('button', { name: 'More' })
    more.focus()
    await userEvent.keyboard('{Enter}')
    await userEvent.keyboard('{ArrowDown}{Enter}')
    expect(onStop).toHaveBeenCalled()
    expect(document.activeElement).toBe(more)
  })

  it('shows plan usage in the menu, and closes on Escape', async () => {
    render(
      <SessionHeader
        session="idle"
        rateLimits={{ five_hour: { type: 'five_hour', status: 'allowed', utilization: 0.34 } }}
        onStop={vi.fn()}
      />,
    )
    await userEvent.click(screen.getByRole('button', { name: 'More' }))
    expect(screen.getByText('34%')).toBeTruthy()
    await userEvent.keyboard('{Escape}')
    expect(screen.queryByRole('menu')).toBeNull()
  })

  it('opens the files panel', async () => {
    const onFiles = vi.fn()
    render(<SessionHeader session="idle" rateLimits={{}} onStop={vi.fn()} onFiles={onFiles} />)
    await userEvent.click(screen.getByRole('button', { name: 'Files' }))
    expect(onFiles).toHaveBeenCalled()
  })
})
