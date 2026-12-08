import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { describe, expect, it, vi } from 'vitest'
import { ThreadTitle } from './ThreadTitle'

describe('ThreadTitle', () => {
  it('renames on Enter', async () => {
    const onRename = vi.fn().mockResolvedValue(undefined)
    render(<ThreadTitle title="Old" onRename={onRename} />)

    await userEvent.click(screen.getByRole('button', { name: 'Rename thread' }))
    const input = screen.getByRole('textbox', { name: 'Thread title' })
    await userEvent.clear(input)
    await userEvent.type(input, '  New title  {Enter}')

    expect(onRename).toHaveBeenCalledWith('New title')
    expect(screen.queryByRole('textbox')).toBeNull()
  })

  it('cancels on Escape without saving', async () => {
    const onRename = vi.fn()
    render(<ThreadTitle title="Old" onRename={onRename} />)

    await userEvent.click(screen.getByRole('button', { name: 'Rename thread' }))
    await userEvent.type(screen.getByRole('textbox', { name: 'Thread title' }), 'x{Escape}')

    expect(onRename).not.toHaveBeenCalled()
    expect(screen.getByRole('heading', { name: 'Old' })).toBeTruthy()
  })

  it('refuses a blank title and does not call the API', async () => {
    const onRename = vi.fn()
    render(<ThreadTitle title="Old" onRename={onRename} />)

    await userEvent.click(screen.getByRole('button', { name: 'Rename thread' }))
    await userEvent.clear(screen.getByRole('textbox', { name: 'Thread title' }))
    await userEvent.click(screen.getByRole('button', { name: 'Save title' }))

    expect(onRename).not.toHaveBeenCalled()
    expect(screen.getByRole('alert').textContent).toBe('A title cannot be blank.')
  })

  it('keeps the editor open with the error when saving fails', async () => {
    const onRename = vi.fn().mockRejectedValue(new Error('title must be 1 to 200 characters'))
    render(<ThreadTitle title="Old" onRename={onRename} />)

    await userEvent.click(screen.getByRole('button', { name: 'Rename thread' }))
    await userEvent.type(screen.getByRole('textbox', { name: 'Thread title' }), '!{Enter}')

    expect(screen.getByRole('alert').textContent).toBe('title must be 1 to 200 characters')
    expect(screen.getByRole('textbox', { name: 'Thread title' })).toBeTruthy()
  })

  it('opens the editor from the title itself', async () => {
    render(<ThreadTitle title="Old" onRename={vi.fn()} />)
    await userEvent.click(screen.getByRole('heading', { name: 'Old' }))
    expect(screen.getByRole('textbox', { name: 'Thread title' })).toBeTruthy()
  })
})
