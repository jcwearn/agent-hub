// The controller's JSON API. Every call is same-origin, behind the proxy that
// signs the user in, so there is no token handling here.

export interface Thread {
  id: number
  title: string
  createdBy: string
  createdAt: string
  updatedAt: string
}

export const MAX_TITLE_LENGTH = 200

export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  })
  if (!res.ok) {
    let message = `${res.status} ${res.statusText}`.trim()
    try {
      const data = (await res.json()) as { error?: string }
      if (data.error) message = data.error
    } catch {
      // Not JSON: the proxy's or the lock's plain-text page. Keep the status.
    }
    throw new ApiError(res.status, message)
  }
  return (await res.json()) as T
}

export async function getMe(): Promise<string> {
  return (await request<{ user: string }>('GET', '/api/me')).user
}

export async function listThreads(): Promise<Thread[]> {
  return (await request<{ threads: Thread[] }>('GET', '/api/threads')).threads
}

export function createThread(title = ''): Promise<Thread> {
  return request<Thread>('POST', '/api/threads', { title })
}

export function renameThread(id: number, title: string): Promise<Thread> {
  return request<Thread>('PATCH', `/api/threads/${id}`, { title })
}
