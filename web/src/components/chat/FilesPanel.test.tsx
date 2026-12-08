import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { FilesPanel } from './FilesPanel'

afterEach(() => vi.unstubAllGlobals())

/** Answers each path with its body, or a JSON error with its status. */
function serve(routes: Record<string, unknown | { status: number; error: string }>) {
  const calls: string[] = []
  vi.stubGlobal(
    'fetch',
    vi.fn(async (url: string) => {
      calls.push(url)
      const body = routes[url]
      if (body === undefined) return Response.json({ error: `no route ${url}` }, { status: 404 })
      if (typeof body === 'object' && body !== null && 'status' in body) {
        const b = body as { status: number; error: string }
        return Response.json({ error: b.error }, { status: b.status })
      }
      return Response.json(body)
    }),
  )
  return calls
}

const repos = [
  { repo: 'octo/app', dir: 'app', error: '' },
  { repo: 'octo/infra', dir: 'infra', error: '' },
  { repo: 'octo/broken', dir: '', error: 'clone failed' },
]

describe('FilesPanel', () => {
  it('browses into a directory and opens a file', async () => {
    serve({
      '/api/threads/3/files?path=': {
        path: '',
        entries: [{ name: 'app', type: 'dir', size: 0 }],
        truncated: false,
      },
      '/api/threads/3/files?path=app': {
        path: 'app',
        entries: [{ name: 'main.go', type: 'file', size: 2048 }],
        truncated: false,
      },
      '/api/threads/3/files/content?path=app%2Fmain.go': {
        path: 'app/main.go',
        size: 13,
        truncated: false,
        binary: false,
        text: 'package main\n',
      },
    })
    render(<FilesPanel threadId={3} repos={repos} open onOpenChange={vi.fn()} />)
    await userEvent.click(await screen.findByRole('button', { name: 'app' }))
    const file = await screen.findByRole('button', { name: /main\.go/ })
    expect(file.textContent).toContain('2.0 KB')
    await userEvent.click(file)
    expect((await screen.findByText(/package main/)).tagName).toBe('PRE')
    await userEvent.click(screen.getByRole('button', { name: 'Back' }))
    // Back to the directory it came from, and the breadcrumb goes to the root.
    await screen.findByRole('button', { name: /main\.go/ })
    await userEvent.click(
      within(screen.getByRole('navigation', { name: 'Path' })).getByRole('button', {
        name: 'workspace',
      }),
    )
    expect(await screen.findByRole('button', { name: 'app' })).toBeTruthy()
  })

  it('says when the session is not running', async () => {
    serve({
      '/api/threads/3/files?path=': {
        status: 409,
        error: 'the session is not running: start the session to see its files',
      },
    })
    render(<FilesPanel threadId={3} repos={repos} open onOpenChange={vi.fn()} />)
    expect((await screen.findByRole('alert')).textContent).toMatch(/start the session/)
  })

  it('shows a binary or cut-short file without its text', async () => {
    serve({
      '/api/threads/3/files?path=': {
        path: '',
        entries: [{ name: 'logo.png', type: 'file', size: 9000 }],
        truncated: false,
      },
      '/api/threads/3/files/content?path=logo.png': {
        path: 'logo.png',
        size: 9000,
        truncated: false,
        binary: true,
        text: '',
      },
    })
    render(<FilesPanel threadId={3} repos={repos} open onOpenChange={vi.fn()} />)
    await userEvent.click(await screen.findByRole('button', { name: /logo\.png/ }))
    expect(await screen.findByText(/A binary file \(8\.8 KB\): not shown/)).toBeTruthy()
  })

  it("shows a repo's changes and diff, and switches repo", async () => {
    const calls = serve({
      '/api/threads/3/files?path=': { path: '', entries: [], truncated: false },
      '/api/threads/3/repos/app/diff': {
        repo: 'app',
        branch: 'agent/fix',
        changes: [
          { path: 'main.go', status: ' M' },
          { path: 'NEW.md', status: '??' },
        ],
        diff: 'diff --git a/main.go b/main.go\n@@ -1 +1,2 @@\n package main\n+func main() {}\n-old\n',
        truncated: false,
      },
      '/api/threads/3/repos/infra/diff': {
        repo: 'infra',
        branch: 'main',
        changes: [],
        diff: '',
        truncated: false,
      },
    })
    render(<FilesPanel threadId={3} repos={repos} open onOpenChange={vi.fn()} />)
    await userEvent.click(screen.getByRole('tab', { name: 'Changes' }))
    expect(await screen.findByText('app on agent/fix')).toBeTruthy()
    const changed = screen.getByRole('list', { name: 'Changed files' })
    expect(changed.textContent).toContain('modifiedmain.go')
    expect(changed.textContent).toContain('newNEW.md')
    const added = screen.getByText('+func main() {}')
    expect(added.className).toContain('bg-green')
    expect(screen.getByText('-old').className).toContain('bg-red')

    // Only repos that were checked out are offered.
    const picker = screen.getByRole('combobox', { name: 'Repo' }) as HTMLSelectElement
    expect([...picker.options].map((o) => o.value)).toEqual(['app', 'infra'])
    await userEvent.selectOptions(picker, 'infra')
    expect(await screen.findByText('No uncommitted changes.')).toBeTruthy()
    expect(calls).toContain('/api/threads/3/repos/infra/diff')

    await userEvent.click(screen.getByRole('button', { name: 'Refresh' }))
    expect(calls.filter((c) => c === '/api/threads/3/repos/infra/diff')).toHaveLength(2)
  })

  it('has nothing to diff before a repo is checked out', async () => {
    serve({ '/api/threads/3/files?path=': { path: '', entries: [], truncated: false } })
    render(<FilesPanel threadId={3} repos={[]} open onOpenChange={vi.fn()} />)
    await userEvent.click(screen.getByRole('tab', { name: 'Changes' }))
    expect(screen.getByText(/No repos in the workspace yet/)).toBeTruthy()
  })
})
