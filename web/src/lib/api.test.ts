import { afterEach, describe, expect, it, vi } from 'vitest'
import {
  ApiError,
  createThread,
  interrupt,
  listThreads,
  renameThread,
  safeVaultUrl,
  sendMessage,
  setModel,
  stopSession,
  stopTask,
} from './api'

function respond(status: number, body: string, contentType = 'application/json') {
  // A fresh Response per call: a body can be read only once.
  const fetchMock = vi.fn(
    async (_input: string, _init?: RequestInit) =>
      new Response(body, { status, headers: { 'Content-Type': contentType } }),
  )
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe('api', () => {
  it('links secret cards only to an https vault', () => {
    expect(safeVaultUrl('https://vault.example.com/#/sm/x')).toBe(
      'https://vault.example.com/#/sm/x',
    )
    for (const bad of [
      'http://vault.example.com',
      'javascript:alert(1)',
      'vault',
      '',
      7,
      undefined,
    ])
      expect(safeVaultUrl(bad)).toBe('https://vault.bitwarden.com')
  })

  it('lists threads', async () => {
    respond(200, '{"threads":[{"id":1,"title":"a"}]}')
    expect(await listThreads()).toEqual([{ id: 1, title: 'a' }])
  })

  it('sends the title as JSON when creating and renaming', async () => {
    const fetchMock = respond(201, '{"id":3,"title":"x"}')
    await createThread()
    expect(fetchMock).toHaveBeenLastCalledWith('/api/threads', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{"title":""}',
    })
    await renameThread(3, 'New name')
    expect(fetchMock).toHaveBeenLastCalledWith('/api/threads/3', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: '{"title":"New name"}',
    })
  })

  it("surfaces the controller's error message", async () => {
    respond(422, '{"error":"title must be 1 to 200 characters"}')
    await expect(renameThread(1, 'x')).rejects.toEqual(
      new ApiError(422, 'title must be 1 to 200 characters'),
    )
  })

  it('keeps the status when the error body is not JSON', async () => {
    respond(403, 'forbidden', 'text/plain')
    const err = await listThreads().catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect((err as ApiError).status).toBe(403)
  })

  it('sends chat commands to their endpoints', async () => {
    const fetchMock = vi.fn(
      async (_input: string, _init?: RequestInit) => new Response(null, { status: 204 }),
    )
    vi.stubGlobal('fetch', fetchMock)
    await sendMessage(4, 'c1', 'hi')
    expect(fetchMock).toHaveBeenLastCalledWith('/api/threads/4/messages', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: '{"clientId":"c1","text":"hi"}',
    })
    await sendMessage(4, 'c2', 'see @app', ['octo/app'])
    expect(fetchMock.mock.lastCall?.[1]?.body).toBe(
      '{"clientId":"c2","text":"see @app","repos":["octo/app"]}',
    )
    await interrupt(4)
    expect(fetchMock).toHaveBeenLastCalledWith('/api/threads/4/interrupt', {
      method: 'POST',
      headers: undefined,
      body: undefined,
    })
    await stopTask(4, 'task/1')
    expect(fetchMock.mock.lastCall?.[0]).toBe('/api/threads/4/tasks/task%2F1/stop')
    await stopSession(4)
    expect(fetchMock.mock.lastCall?.[0]).toBe('/api/threads/4/session/stop')
  })

  it('sets the model, null for the default', async () => {
    const fetchMock = respond(200, '{"id":4,"title":"t"}')
    await setModel(4, null)
    expect(fetchMock).toHaveBeenLastCalledWith('/api/threads/4/model', {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: '{"model":null}',
    })
  })
})
