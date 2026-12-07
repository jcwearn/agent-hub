import { afterEach, describe, expect, it, vi } from 'vitest'
import { ApiError, createThread, listThreads, renameThread } from './api'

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
})
