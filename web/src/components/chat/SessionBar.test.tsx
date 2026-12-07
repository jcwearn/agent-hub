import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { SessionBar } from './SessionBar'

describe('SessionBar', () => {
  it('shows the mode and changes it', async () => {
    const onMode = vi.fn().mockResolvedValue(undefined)
    render(
      <SessionBar
        session="idle"
        model=""
        mode="acceptEdits"
        rateLimits={{}}
        onModel={vi.fn()}
        onMode={onMode}
        onStop={vi.fn()}
      />,
    )
    const picker = screen.getByRole('combobox', { name: 'Permission mode' }) as HTMLSelectElement
    expect(picker.value).toBe('acceptEdits')
    await userEvent.selectOptions(picker, 'plan')
    expect(onMode).toHaveBeenCalledWith('plan')
  })
})
