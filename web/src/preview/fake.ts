// A backend for the preview: fetch and EventSource answered from a state's
// fixtures, so the real App renders with no controller behind it.
import type { StoredEvent } from '@/lib/transcript'
import type { PreviewState } from './states'

export const THREAD_ID = 1

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { 'Content-Type': 'application/json' } })

export function installFakeBackend(state: PreviewState) {
  const now = Date.now()
  const ago = (min: number) => new Date(now - min * 60_000).toISOString()
  const thread = {
    id: THREAD_ID,
    title: state.title,
    model: state.model,
    mode: state.mode ?? 'acceptEdits',
    createdBy: 'you@example.com',
    createdAt: ago(5),
    updatedAt: ago(0),
  }
  const others = ['Bump the chart version', 'Fix the flaky login test', 'New thread'].map(
    (title, i) => ({
      ...thread,
      id: i + 2,
      title,
      createdAt: ago(60 * (i + 1)),
      updatedAt: ago(60 * (i + 1)),
    }),
  )

  window.fetch = async (input, init) => {
    const url = new URL(typeof input === 'string' ? input : input.toString(), location.href)
    const method = init?.method ?? 'GET'
    const path = url.pathname
    if (path === '/api/me')
      return json({ user: 'you@example.com', vaultUrl: 'https://vault.example.com' })
    if (path === '/api/threads')
      return json(method === 'GET' ? { threads: [thread, ...others] } : thread)
    if (path === '/api/repos')
      return json(
        ['example/app', 'example/infra'].map((full_name) => ({
          full_name,
          default_branch: 'main',
          private: false,
        })),
      )
    if (path === '/api/prs') return json({ prs: state.prs ?? [] })
    if (path === '/api/usage/plan') return json({ windows: state.plan ?? [] })
    if (path === '/api/threads/deleted') return json({ threads: state.deleted ?? [] })
    if (path === `/api/threads/${THREAD_ID}/repos`) return json({ repos: state.repos ?? [] })
    if (path === `/api/threads/${THREAD_ID}/files`)
      return json(fakeListing(url.searchParams.get('path') ?? ''))
    if (path === `/api/threads/${THREAD_ID}/files/content`)
      return json({
        path: url.searchParams.get('path'),
        size: 120,
        truncated: false,
        binary: false,
        text: SAMPLE_FILE,
      })
    if (path.startsWith(`/api/threads/${THREAD_ID}/repos/`)) return json(SAMPLE_DIFF)
    if (method === 'PATCH') {
      const body = JSON.parse(String(init?.body ?? '{}')) as Record<string, unknown>
      return json({ ...thread, ...body })
    }
    return new Response(null, { status: 204 })
  }

  window.EventSource = FakeEventSource(state) as unknown as typeof EventSource
}

function FakeEventSource(state: PreviewState) {
  return class extends EventTarget {
    static readonly CONNECTING = 0
    static readonly OPEN = 1
    static readonly CLOSED = 2
    readyState = 1
    onopen: ((e: Event) => void) | null = null
    onerror: ((e: Event) => void) | null = null

    constructor(url: string) {
      super()
      // Replay only on the first open: a reconnect asks for events after the last.
      const replay = !url.includes('after=')
      setTimeout(() => {
        // StrictMode opens and closes a first stream at once: it replays nothing.
        if (this.readyState === 2) return
        this.onopen?.(new Event('open'))
        if (!replay) return
        state.events.forEach((e, i) => {
          const event: StoredEvent = { seq: i + 1, createdAt: new Date().toISOString(), ...e }
          this.dispatchEvent(new MessageEvent('event', { data: JSON.stringify(event) }))
        })
        for (const text of state.streaming ?? []) {
          const delta = {
            type: 'stream_event',
            parent_tool_use_id: null,
            event: { type: 'content_block_delta', index: 0, delta: { type: 'text_delta', text } },
          }
          this.dispatchEvent(new MessageEvent('delta', { data: JSON.stringify(delta) }))
        }
      }, 0)
    }

    close() {
      this.readyState = 2
    }
  }
}

function fakeListing(path: string) {
  const entries =
    path === ''
      ? [
          { name: 'app', type: 'dir', size: 0 },
          { name: 'infra', type: 'dir', size: 0 },
        ]
      : [
          { name: 'cmd', type: 'dir', size: 0 },
          { name: 'internal', type: 'dir', size: 0 },
          { name: 'README.md', type: 'file', size: 2140 },
          { name: 'go.mod', type: 'file', size: 812 },
          { name: 'main.go', type: 'file', size: 120 },
        ]
  return { path, entries, truncated: false }
}

const SAMPLE_FILE = `package main

import "fmt"

func main() {
\tfmt.Println("hello")
}
`

const SAMPLE_DIFF = {
  repo: 'example/app',
  branch: 'agent/t1-retry',
  changes: [
    { path: 'internal/client/retry.go', status: 'M' },
    { path: 'internal/client/retry_test.go', status: '??' },
  ],
  diff: `diff --git a/internal/client/retry.go b/internal/client/retry.go
--- a/internal/client/retry.go
+++ b/internal/client/retry.go
@@ -12,7 +12,9 @@ func Do(ctx context.Context, req *http.Request) (*http.Response, error) {
-\tfor i := 0; i < 3; i++ {
+\tfor i := 0; i < maxAttempts; i++ {
+\t\tif i > 0 {
+\t\t\ttime.Sleep(backoff(i))
+\t\t}
 \t\tresp, err := client.Do(req)
`,
  truncated: false,
}
