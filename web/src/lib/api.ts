// The controller's JSON API. Every call is same-origin, behind the proxy that
// signs the user in, so there is no token handling here.

export interface Thread {
  id: number
  title: string
  /** The pinned model; absent for agent-config's default. */
  model?: string
  /** The permission mode the thread's sessions start in. */
  mode: Mode
  createdBy: string
  createdAt: string
  updatedAt: string
}

export type Mode = 'default' | 'acceptEdits' | 'plan' | 'auto'

export const MAX_TITLE_LENGTH = 200

/** What the controller calls a thread created without a title. */
export const DEFAULT_TITLE = 'New thread'

export class ApiError extends Error {
  readonly status: number

  constructor(status: number, message: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await send(method, path, body)
  return (await res.json()) as T
}

/** request for endpoints that answer 202 or 204 with nothing the UI needs. */
async function command(method: string, path: string, body?: unknown): Promise<void> {
  await send(method, path, body)
}

async function send(method: string, path: string, body?: unknown): Promise<Response> {
  return check(
    await fetch(path, {
      method,
      headers: body === undefined ? undefined : { 'Content-Type': 'application/json' },
      body: body === undefined ? undefined : JSON.stringify(body),
    }),
  )
}

/** Throws an ApiError, with the server's message, unless res is ok. */
async function check(res: Response): Promise<Response> {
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
  return res
}

export async function getMe(): Promise<string> {
  return (await request<{ user: string }>('GET', '/api/me')).user
}

export const defaultVaultUrl = 'https://vault.bitwarden.com'

/** v if it is an https URL, else the default Bitwarden web vault. */
export function safeVaultUrl(v: unknown): string {
  try {
    if (typeof v === 'string' && new URL(v).protocol === 'https:') return v
  } catch {
    // Not a URL.
  }
  return defaultVaultUrl
}

let vaultUrl: Promise<string> | undefined

/** The Bitwarden web vault secret cards link to, read once from /api/me. */
export function getVaultUrl(): Promise<string> {
  vaultUrl ??= request<{ vaultUrl?: unknown }>('GET', '/api/me').then(
    (me) => safeVaultUrl(me.vaultUrl),
    () => defaultVaultUrl,
  )
  return vaultUrl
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

// Chat. Results arrive on the thread's event stream (see events.ts), so most
// calls return nothing.

/** Queues a message. clientId makes a retry harmless. repos are those it
 * names (full names), checked out before the agent reads it. */
export function sendMessage(
  threadId: number,
  clientId: string,
  text: string,
  repos: string[] = [],
  attachments: number[] = [],
): Promise<void> {
  return command('POST', `/api/threads/${threadId}/messages`, {
    clientId,
    text,
    ...(repos.length ? { repos } : {}),
    ...(attachments.length ? { attachments } : {}),
  })
}

/** A file uploaded to a thread, to send with a message. */
export interface Attachment {
  id: number
  name: string
  /** From the file's bytes: png, jpeg, gif or webp images, text/plain, or
   * application/octet-stream. */
  mediaType: string
  size: number
}

/** The server's limits on attachments. */
export const MAX_ATTACHMENT_BYTES = 10 << 20
export const MAX_MESSAGE_ATTACHMENTS = 5

/** Images the agent sees, and the page shows as thumbnails. */
export const isImage = (mediaType: string) =>
  ['image/png', 'image/jpeg', 'image/gif', 'image/webp'].includes(mediaType)

export async function uploadAttachment(threadId: number, file: File): Promise<Attachment> {
  const form = new FormData()
  form.append('file', file, file.name || 'pasted')
  const res = await check(
    await fetch(`/api/threads/${threadId}/attachments`, { method: 'POST', body: form }),
  )
  return (await res.json()) as Attachment
}

export const attachmentUrl = (threadId: number, id: number) =>
  `/api/threads/${threadId}/attachments/${id}`

/** A repo the GitHub App is installed on, which a message can name. */
export interface Repo {
  full_name: string
  default_branch: string
  private: boolean
}

export function listRepos(): Promise<Repo[]> {
  return request<Repo[]>('GET', '/api/repos')
}

export interface PullRequest {
  number: number
  title?: string
  state: 'open' | 'closed' | 'merged'
  draft: boolean
  url: string
}

/** One of a thread's repos, with the agent/ branches the thread created. */
export interface ThreadRepo {
  repo: string
  url: string
  branches: { name: string; pr: PullRequest | null }[]
}

export async function threadRepos(threadId: number): Promise<ThreadRepo[]> {
  return (await request<{ repos: ThreadRepo[] }>('GET', `/api/threads/${threadId}/repos`)).repos
}

/** An open pull request from a recent thread's agent/ branch. */
export interface OpenPR extends PullRequest {
  repo: string
  branch: string
  threadId: number
  threadTitle: string
}

export async function openPRs(): Promise<OpenPR[]> {
  return (await request<{ prs: OpenPR[] }>('GET', '/api/prs')).prs
}

/** One of the subscription's usage windows, as the credential proxy last saw it. */
export interface PlanWindow {
  type: string
  status?: string
  /** 0 to 1. */
  utilization?: number
  /** Milliseconds since the epoch. */
  resetsAt?: number
}

export async function planUsage(): Promise<PlanWindow[]> {
  return (await request<{ windows: PlanWindow[] }>('GET', '/api/usage/plan')).windows
}

export function resumeNow(threadId: number): Promise<void> {
  return command('POST', `/api/threads/${threadId}/resume`)
}

export function dontResume(threadId: number): Promise<void> {
  return command('DELETE', `/api/threads/${threadId}/resume`)
}

export function interrupt(threadId: number): Promise<void> {
  return command('POST', `/api/threads/${threadId}/interrupt`)
}

export function stopTask(threadId: number, taskId: string): Promise<void> {
  return command('POST', `/api/threads/${threadId}/tasks/${encodeURIComponent(taskId)}/stop`)
}

/** Pins the thread's model, or returns it to the default with null. */
export function setModel(threadId: number, model: string | null): Promise<Thread> {
  return request<Thread>('PATCH', `/api/threads/${threadId}/model`, { model })
}

/** Sets the thread's permission mode, and switches a running session to it. */
export function setMode(threadId: number, mode: Mode): Promise<Thread> {
  return request<Thread>('PATCH', `/api/threads/${threadId}/mode`, { mode })
}

/** An answer to a permission request. mode and remember go only with allow;
 * answers on a deny are kept for the card ("chat about this") and never reach
 * the agent. */
export interface DecisionBody {
  allow: boolean
  /** Told to the model on a deny. */
  message?: string
  /** AskUserQuestion's answers, keyed by question text. */
  answers?: Record<string, string>
  /** The mode to switch to before the tool runs (approving a plan). */
  mode?: Mode
  /** Apply the request's suggested allow rules for the rest of the session. */
  remember?: boolean
}

export function decidePermission(
  threadId: number,
  requestId: string,
  decision: DecisionBody,
): Promise<void> {
  return command(
    'POST',
    `/api/threads/${threadId}/permissions/${encodeURIComponent(requestId)}`,
    decision,
  )
}

export interface HandoffBody {
  response: 'done' | 'output' | 'declined'
  text?: string
}

/** Answers a handoff card; the answer reaches the agent as a message. */
export function answerHandoff(
  threadId: number,
  requestId: string,
  body: HandoffBody,
): Promise<void> {
  return command('POST', `/api/threads/${threadId}/handoffs/${encodeURIComponent(requestId)}`, body)
}

export type SecretReason = 'wrong_keys' | 'not_now' | 'use_handoff' | 'other'

/** An answer to a secret card. There is no free text: nothing typed here
 * could carry a secret value. */
export type SecretBody =
  { response: 'approve' } | { response: 'created' } | { response: 'declined'; reason: SecretReason }

/** Answers a secret card. Approve moves it on to the secret stage; created
 * and declined reach the agent as a message. */
export function answerSecret(threadId: number, requestId: string, body: SecretBody): Promise<void> {
  return command('POST', `/api/threads/${threadId}/secrets/${encodeURIComponent(requestId)}`, body)
}

/** A deleted thread, restorable until purgeAt. */
export interface DeletedThread extends Thread {
  deletedAt: string
  purgeAt: string
}

/** Stops the thread's session and hides the thread; it can be restored
 * until it is purged. */
export function deleteThread(threadId: number): Promise<void> {
  return command('DELETE', `/api/threads/${threadId}`)
}

export async function deletedThreads(): Promise<DeletedThread[]> {
  return (await request<{ threads: DeletedThread[] }>('GET', '/api/threads/deleted')).threads
}

export function restoreThread(threadId: number): Promise<Thread> {
  return request<Thread>('POST', `/api/threads/${threadId}/restore`)
}

export function stopSession(threadId: number): Promise<void> {
  return command('POST', `/api/threads/${threadId}/session/stop`)
}

/** Starts the live session over without resume: the transcript, workspace
 * and pull requests stay. */
export function newSession(threadId: number): Promise<void> {
  return command('POST', `/api/threads/${threadId}/session/new`)
}

// The live session's workspace. Without a live session these answer 409.

export interface FileEntry {
  name: string
  type: 'dir' | 'file' | 'symlink' | 'other'
  size: number
}

export interface Listing {
  /** Relative to the workspace; '' is its root. */
  path: string
  entries: FileEntry[]
  truncated: boolean
}

export interface FileContent {
  path: string
  size: number
  /** Only the first 512 KB is sent. */
  truncated: boolean
  binary: boolean
  text: string
}

export interface RepoDiff {
  repo: string
  branch: string
  changes: { path: string; status: string }[]
  diff: string
  truncated: boolean
}

export const listFiles = (threadId: number, path: string) =>
  request<Listing>('GET', `/api/threads/${threadId}/files?path=${encodeURIComponent(path)}`)

export const readFile = (threadId: number, path: string) =>
  request<FileContent>(
    'GET',
    `/api/threads/${threadId}/files/content?path=${encodeURIComponent(path)}`,
  )

export const repoDiff = (threadId: number, dir: string) =>
  request<RepoDiff>('GET', `/api/threads/${threadId}/repos/${encodeURIComponent(dir)}/diff`)
