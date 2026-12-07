import { render, screen, within } from '@testing-library/react'
import { describe, expect, it } from 'vitest'
import { ToolCard } from './ToolCard'

describe('ToolCard', () => {
  it('shows a Bash command and its output', () => {
    render(
      <ToolCard
        name="Bash"
        input={{ command: 'go test ./...', description: 'Run the tests' }}
        result={{ text: 'ok ./internal/store', isError: false }}
      />,
    )
    expect(screen.getByText('Run the tests')).toBeTruthy()
    expect(screen.getByText('$ go test ./...')).toBeTruthy()
    expect(screen.getByText('ok ./internal/store')).toBeTruthy()
    expect(screen.queryByLabelText('Running')).toBeNull()
  })

  it('marks a call still running, and one that failed', () => {
    const { rerender } = render(<ToolCard name="Bash" input={{ command: 'make' }} />)
    expect(screen.getByLabelText('Running')).toBeTruthy()
    rerender(
      <ToolCard name="Bash" input={{ command: 'make' }} result={{ text: 'boom', isError: true }} />,
    )
    expect(screen.getByLabelText('Failed')).toBeTruthy()
  })

  it('shows an Edit as a diff', () => {
    render(
      <ToolCard
        name="Edit"
        input={{ file_path: '/workspace/a.go', old_string: 'x := 1', new_string: 'x := 2' }}
        result={{ text: 'ok', isError: false }}
      />,
    )
    expect(screen.getAllByText('/workspace/a.go').length).toBeGreaterThan(0)
    const diff = screen.getByLabelText('Diff')
    expect(within(diff).getByText('- x := 1')).toBeTruthy()
    expect(within(diff).getByText('+ x := 2')).toBeTruthy()
  })

  it('shows a Write as all additions', () => {
    render(<ToolCard name="Write" input={{ file_path: '/workspace/new.md', content: 'a\nb' }} />)
    const diff = screen.getByLabelText('Diff')
    expect(within(diff).getByText('+ a')).toBeTruthy()
    expect(within(diff).queryByText(/^-/)).toBeNull()
  })

  it('shows an excerpt of a Read', () => {
    const text = Array.from({ length: 50 }, (_, i) => `line ${i + 1}`).join('\n')
    render(
      <ToolCard
        name="Read"
        input={{ file_path: '/workspace/big.txt' }}
        result={{ text, isError: false }}
      />,
    )
    expect(screen.getByText(/line 40$/)).toBeTruthy()
    expect(screen.queryByText(/line 41/)).toBeNull()
    expect(screen.getByText('…and 10 more lines')).toBeTruthy()
  })

  it('falls back to the input as JSON for other tools', () => {
    render(
      <ToolCard
        name="WebFetch"
        input={{ url: 'https://example.com' }}
        result={{ text: 'fetched', isError: false }}
      />,
    )
    expect(screen.getByText(/"url": "https:\/\/example.com"/)).toBeTruthy()
    expect(screen.getByText('fetched')).toBeTruthy()
  })
})
