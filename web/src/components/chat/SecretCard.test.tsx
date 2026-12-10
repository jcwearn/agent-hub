import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, describe, expect, it, vi } from 'vitest'
import type { Item, SecretKey } from '@/lib/transcript'
import { SecretCard } from './SecretCard'

type Secret = Extract<Item, { kind: 'secret' }>

afterEach(() => vi.unstubAllGlobals())

const own: SecretKey = {
  name: 'demo.demo-app.API_TOKEN',
  store: 'bitwarden',
  class: 'own',
  reasons: [],
  description: 'The API token from the vendor dashboard',
  kind: 'entered',
}
const random: SecretKey = {
  name: 'demo.demo-app.SESSION_KEY',
  store: 'bitwarden',
  class: 'own',
  reasons: [],
  description: 'Signs session cookies',
  kind: 'random',
}
const risky: SecretKey = {
  name: 'demo.demo-app.DB_PASSWORD',
  store: 'bitwarden-cloudflare',
  class: 'approval',
  reasons: ['already used in "apps/demo/deployment.yaml" on main'],
  description: 'The database password',
  kind: 'random',
}

const card = (over: Partial<Secret> = {}): Secret => ({
  kind: 'secret',
  id: 's1',
  repo: 'example/infra',
  branch: 'agent/demo-secrets',
  path: 'apps/demo/externalsecret.yaml',
  namespace: 'demo',
  names: ['demo-app'],
  keys: [own, random],
  status: 'pending',
  ...over,
})

type Call = [string, RequestInit | undefined]

/** Answers /api/me with a vault URL, and every POST with status. */
function stubFetch(status = 202, error = '') {
  const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
    if (url === '/api/me' && !init?.method?.startsWith('P'))
      return Response.json({ user: 'you@example.com', vaultUrl: 'https://vault.example.com' })
    return status < 300 ? new Response(null, { status }) : Response.json({ error }, { status })
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

const posts = (fetchMock: ReturnType<typeof stubFetch>) =>
  (fetchMock.mock.calls as unknown as Call[])
    .filter(([, init]) => init?.method === 'POST')
    .map(([url, init]) => [url, init?.body])

const noField = (container: HTMLElement) =>
  expect(container.querySelectorAll('input, textarea, select, [contenteditable]')).toHaveLength(0)

describe('SecretCard', () => {
  it('asks for approval with the reasons, and approves', async () => {
    const fetchMock = stubFetch(200)
    const { container } = render(
      <SecretCard threadId={7} item={card({ status: 'needs_approval', keys: [own, risky] })} />,
    )
    noField(container)
    const toApprove = screen.getByRole('list', { name: 'Keys to approve' })
    expect(within(toApprove).getByText('demo.demo-app.DB_PASSWORD')).toBeTruthy()
    expect(
      within(toApprove).getByText(/already used in "apps\/demo\/deployment.yaml"/),
    ).toBeTruthy()
    expect(
      within(screen.getByRole('list', { name: 'Other keys' })).getByText(own.name),
    ).toBeTruthy()
    expect(screen.queryByRole('button', { name: 'Created' })).toBeNull()
    await userEvent.click(screen.getByRole('button', { name: 'Approve' }))
    expect(posts(fetchMock)).toEqual([['/api/threads/7/secrets/s1', '{"response":"approve"}']])
  })

  it('stays usable after Approve moves it to the secret stage', async () => {
    const fetchMock = stubFetch(200)
    const { rerender } = render(
      <SecretCard threadId={7} item={card({ status: 'needs_approval', keys: [own, risky] })} />,
    )
    await userEvent.click(screen.getByRole('button', { name: 'Approve' }))
    rerender(
      <SecretCard
        threadId={7}
        item={card({ status: 'pending', keys: [own, risky], approvedBy: 'you@example.com' })}
      />,
    )
    expect(screen.getByText(/Approved by you@example.com/)).toBeTruthy()
    await userEvent.click(screen.getByRole('button', { name: 'Created' }))
    expect(posts(fetchMock)[1]).toEqual(['/api/threads/7/secrets/s1', '{"response":"created"}'])
  })

  it('declines with a fixed reason only', async () => {
    const fetchMock = stubFetch()
    const { container } = render(<SecretCard threadId={7} item={card()} />)
    await userEvent.click(screen.getByRole('button', { name: 'Decline' }))
    noField(container)
    const group = screen.getByRole('group', { name: 'Decline reason' })
    expect(
      within(group)
        .getAllByRole('button')
        .map((b) => b.textContent),
    ).toEqual(['Wrong keys', 'Not now', 'Use a handoff instead', 'Other', 'Back'])
    await userEvent.click(within(group).getByRole('button', { name: 'Not now' }))
    expect(posts(fetchMock)).toEqual([
      ['/api/threads/7/secrets/s1', '{"response":"declined","reason":"not_now"}'],
    ])
  })

  it('shows the secret stage: names to copy, the command for random keys, the vault', async () => {
    const writeText = vi.fn(async () => {})
    const fetchMock = stubFetch()
    vi.stubGlobal('navigator', { clipboard: { writeText } })
    const { container } = render(<SecretCard threadId={7} item={card()} />)
    noField(container)
    await userEvent.click(screen.getByRole('button', { name: `Copy ${own.name}` }))
    expect(writeText).toHaveBeenLastCalledWith(own.name)
    // One command, for the one random key.
    expect(screen.getAllByRole('button', { name: 'Copy the command' })).toHaveLength(1)
    await userEvent.click(screen.getByRole('button', { name: 'Copy the command' }))
    expect(writeText).toHaveBeenLastCalledWith("openssl rand -hex 32 | tr -d '\\n' | pbcopy")
    expect(screen.getAllByText(/The agent says:/, { selector: 'p' })[0].textContent).toBe(
      `The agent says: “${own.description}”`,
    )
    const link = await screen.findByRole('link', { name: /Open Bitwarden/ })
    await vi.waitFor(() => expect(link.getAttribute('href')).toBe('https://vault.example.com'))
    expect(link.getAttribute('rel')).toBe('noopener noreferrer')
    await userEvent.click(screen.getByRole('button', { name: 'Created' }))
    expect(posts(fetchMock)).toEqual([['/api/threads/7/secrets/s1', '{"response":"created"}']])
  })

  it('offers no generated value for a key that needed approval', () => {
    stubFetch()
    render(<SecretCard threadId={7} item={card({ keys: [risky], approvedBy: 'a@example.com' })} />)
    expect(screen.queryByRole('button', { name: 'Copy the command' })).toBeNull()
    expect(screen.getByText(/may already hold a live credential/)).toBeTruthy()
    expect(screen.getByText('bitwarden-cloudflare')).toBeTruthy()
  })

  it('shows hidden characters in agent text as escapes, and cuts long reasons', () => {
    stubFetch()
    const long = 'x'.repeat(300)
    render(
      <SecretCard
        threadId={7}
        item={card({
          status: 'needs_approval',
          branch: 'agent/demo\u202egnp.txt',
          keys: [{ ...risky, reasons: ['looks \u202esafe', long], description: 'ok\u202e!' }],
        })}
      />,
    )
    expect(screen.getByText('agent/demo\\u{202e}gnp.txt')).toBeTruthy()
    expect(screen.getByText('looks \\u{202e}safe')).toBeTruthy()
    expect(screen.getByText(/^x+…$/).textContent).toHaveLength(200)
    expect(screen.getByText('ok\\u{202e}!')).toBeTruthy()
  })

  it('shows a refused answer', async () => {
    stubFetch(409, 'the ExternalSecret changed since the card was raised')
    render(<SecretCard threadId={7} item={card()} />)
    await userEvent.click(screen.getByRole('button', { name: 'Created' }))
    expect((await screen.findByRole('alert')).textContent).toContain('changed since')
    expect(screen.getByRole('button', { name: 'Created' }).hasAttribute('disabled')).toBe(false)
  })

  it.each([
    ['created', { decidedBy: 'you@example.com' }, /Created: demo-app/],
    ['declined', { decidedBy: 'you@example.com', reason: 'wrong_keys' }, /Declined \(Wrong keys\)/],
    ['synced_notified', {}, /No longer waiting/],
  ] as const)('folds a %s card with no buttons or fields', (status, extra, line) => {
    stubFetch()
    const { container } = render(<SecretCard threadId={7} item={card({ status, ...extra })} />)
    noField(container)
    expect(screen.getByText(line)).toBeTruthy()
    for (const name of ['Approve', 'Created', 'Decline'])
      expect(screen.queryByRole('button', { name })).toBeNull()
    expect(screen.queryByRole('button', { name: 'Copy the command' })).toBeNull()
  })
})
