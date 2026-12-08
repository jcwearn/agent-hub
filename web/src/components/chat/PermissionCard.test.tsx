import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { PermissionCard } from './PermissionCard'

afterEach(() => vi.unstubAllGlobals())

const request = {
  kind: 'permission' as const,
  id: 'req-1',
  toolName: 'Bash',
  input: { command: 'make deploy' },
  title: 'Claude wants to run make deploy',
}

describe('PermissionCard', () => {
  it('posts the decision', async () => {
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)
    render(<PermissionCard threadId={7} item={request} />)
    expect(screen.getByText('make deploy')).toBeTruthy()

    await userEvent.click(screen.getByRole('button', { name: 'Deny' }))
    expect(fetchMock).toHaveBeenCalledWith('/api/threads/7/permissions/req-1', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{"allow":false}',
    })
    // Until the decision comes back on the event stream, no second answer.
    expect((screen.getByRole('button', { name: 'Allow' }) as HTMLButtonElement).disabled).toBe(true)
  })

  it('names the GitHub actions approving lets through, and offers no "don\'t ask again"', async () => {
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)
    render(
      <PermissionCard
        threadId={7}
        item={{
          ...request,
          input: { command: 'git push' },
          reason: 'Needs your approval on GitHub',
          approvals: ['push to renovate/x in octo/k3s-cluster'],
        }}
      />,
    )
    const actions = screen.getByRole('list', { name: 'GitHub actions' })
    expect(actions.textContent).toBe('push to renovate/x in octo/k3s-cluster')
    expect(screen.queryByRole('button', { name: /don.t ask again/ })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Allow' }))
    expect(fetchMock).toHaveBeenCalledWith(
      '/api/threads/7/permissions/req-1',
      expect.objectContaining({ body: '{"allow":true}' }),
    )
  })

  it('shows a failure and lets the user try again', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('{"error":"the agent is not connected"}', { status: 409 })),
    )
    render(<PermissionCard threadId={7} item={request} />)
    await userEvent.click(screen.getByRole('button', { name: 'Allow' }))
    expect(screen.getByRole('alert').textContent).toBe('the agent is not connected')
    expect((screen.getByRole('button', { name: 'Allow' }) as HTMLButtonElement).disabled).toBe(
      false,
    )
  })

  it("offers don't ask again only with allow suggestions, and sends remember", async () => {
    const fetchMock = vi.fn(async () => new Response(null, { status: 204 }))
    vi.stubGlobal('fetch', fetchMock)
    const { rerender } = render(<PermissionCard threadId={7} item={request} />)
    expect(screen.queryByRole('button', { name: "Allow, don't ask again" })).toBeNull()

    rerender(
      <PermissionCard
        threadId={7}
        item={{
          ...request,
          suggestions: [
            {
              type: 'addRules',
              behavior: 'allow',
              rules: [{ toolName: 'Bash', ruleContent: 'make deploy:*' }],
              destination: 'localSettings',
            },
            { type: 'setMode', mode: 'acceptEdits', destination: 'session' },
          ],
        }}
      />,
    )
    expect(
      screen.getByText(/allows Bash\(make deploy:\*\) for the rest of this session/),
    ).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: "Allow, don't ask again" }))
    expect((fetchMock.mock.calls[0] as unknown as [string, RequestInit])[1]).toMatchObject({
      body: '{"allow":true,"remember":true}',
    })
  })

  it('closes once decided or expired', () => {
    const { rerender } = render(
      <PermissionCard
        threadId={7}
        item={{ ...request, decision: { allow: true, by: 'me@example.com' } }}
      />,
    )
    expect(screen.queryByRole('button')).toBeNull()
    // Folded to one line, which opens to the request.
    expect(screen.getByText(/^Allowed: .* by me@example\.com$/)).toBeTruthy()
    expect(screen.getByRole('region').querySelector('details')!.open).toBe(false)
    rerender(<PermissionCard threadId={7} item={{ ...request, expired: true }} />)
    expect(screen.getByText('No longer waiting.')).toBeTruthy()
  })
})
