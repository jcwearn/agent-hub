// Folds a thread's event stream into what the chat view shows. Pure: the same
// events always give the same transcript, so a reload (a replay from seq 0)
// and a live session end up identical.

import { isImage, type Attachment } from './api'

/** A stored event, as GET /api/threads/{id}/events sends it. */
export interface StoredEvent {
  seq: number
  turnId?: number
  kind: string
  payload: unknown
  createdAt: string
}

export type SessionState = 'none' | 'starting' | 'running' | 'idle' | 'stopped' | 'crashed'

export type Item =
  | {
      kind: 'user'
      id: number
      text: string
      createdBy: string
      state: 'queued' | 'delivered' | 'failed'
      reason?: string
      attachments: Attachment[]
    }
  | { kind: 'text'; key: string; text: string }
  | { kind: 'tool'; id: string; name: string; input: Record<string, unknown>; result?: ToolResult }
  | { kind: 'turn'; id: number; startedBy: 'agent' }
  | { kind: 'turn_end'; id: number; status: 'interrupted' | 'failed'; reason?: string }
  | { kind: 'session'; key: number; state: 'stopped' | 'crashed' | 'new'; reason?: string }
  | {
      kind: 'permission'
      id: string
      toolName: string
      input: Record<string, unknown>
      title?: string
      reason?: string
      /** The SDK's suggested rules for "don't ask again". */
      suggestions?: unknown[]
      /** What approving lets through on GitHub, once each. */
      approvals?: string[]
      decision?: Decision
      expired?: boolean
    }
  | {
      kind: 'handoff'
      id: string
      /** merge: an await_merge card, waiting on the pull request from branch in
       * repo. */
      cardKind?: 'merge'
      repo?: string
      title: string
      why: string
      branch?: string
      commands: string[]
      expected: string
      answer?: HandoffAnswer
    }
  | {
      kind: 'secret'
      /** The card's request id (the secret_request payload's requestId). */
      id: string
      repo: string
      branch: string
      path: string
      namespace: string
      names: string[]
      keys: SecretKey[]
      /** needs_approval and pending are open; anything else is not. */
      status: string
      reason?: string
      approvedBy?: string
      decidedBy?: string
    }
  | { kind: 'notice'; key: string; text: string; error?: boolean }
  /** A resume after a usage limit, pending until the next turn or a cancel. */
  | { kind: 'resume'; key: number; at: string; attempt: number; known: boolean }

/** One Bitwarden name a secret card asks for. */
export interface SecretKey {
  name: string
  store: string
  class: 'own' | 'approval'
  reasons: string[]
  /** The agent's words. */
  description: string
  kind: 'entered' | 'random'
}

export type HandoffResponse = 'done' | 'output' | 'declined'

/** A handoff card's answer, as the handoff_answered event records it. */
export interface HandoffAnswer {
  response: HandoffResponse
  text?: string
  by: string
}

/** A decided permission request, as the permission_decision event records it. */
export interface Decision {
  allow: boolean
  by: string
  message?: string
  answers?: Record<string, string>
  mode?: string
  remember?: boolean
}

export interface ToolResult {
  text: string
  isError: boolean
  /** attach_screenshot's images; other tools' images stay "[image]". */
  images?: ToolImage[]
}

export interface ToolImage {
  mediaType: string
  data: string
}

export const screenshotTool = 'mcp__agent-hub__attach_screenshot'

export interface Task {
  id: string
  description: string
}

export interface RateLimit {
  type: string
  status: string
  /** 0 to 1. */
  utilization?: number
  /** Milliseconds since the epoch. */
  resetsAt?: number
}

/** A skill linked from one of the thread's repos. */
export interface RepoSkill {
  /** What the agent calls it: the repo's directory, a dash, the skill's. */
  name: string
  repo: string
  description: string
}

/** One of the thread's repos as agent-host checked it out. */
export interface WorkspaceRepo {
  repo: string
  dir: string
  error: string
}

export interface Transcript {
  /** The last stored event folded in; the stream resumes after it. */
  lastSeq: number
  items: Item[]
  /** Text the model is writing now, from token deltas. */
  streaming: string
  session: SessionState
  sessionReason?: string
  /** The permission mode the session last reported; '' until it does, and
   * again once it ends. */
  mode: string
  /** The running turn, if any. */
  turnId: number | null
  /** When the running turn started (its event's createdAt). */
  turnStartedAt?: string
  tasks: Task[]
  rateLimits: Record<string, RateLimit>
  usage: Usage
  /** The session's slash commands, from its last init. */
  slashCommands: string[]
  /** The workspace as last reported: the thread's repos and their skills. */
  workspace: { repos: WorkspaceRepo[]; skills: RepoSkill[] }
  /** A title the controller gave the thread from its first message. */
  title?: string
}

/** Context and spend, from the SDK's own usage numbers. */
export interface Usage {
  /** Tokens in the last main-thread request: input + cache read + cache write. */
  context?: number
  /** The model's context window, from the last result's modelUsage (none before a turn ends). */
  window?: number
  /** Session cost in USD, summed across SDK queries. */
  cost?: number
  /** The current query's cumulative total_cost_usd, to tell a new query by a drop. */
  queryCost?: number
  /** Summed over main-thread API messages as they arrive, each counted once. */
  cacheRead: number
  cacheWrite: number
  /** The last API message counted: the SDK repeats its usage on each content block. */
  lastMessageId?: string
}

export const emptyTranscript: Transcript = {
  lastSeq: 0,
  items: [],
  streaming: '',
  session: 'none',
  mode: '',
  turnId: null,
  tasks: [],
  rateLimits: {},
  usage: { cacheRead: 0, cacheWrite: 0 },
  slashCommands: [],
  workspace: { repos: [], skills: [] },
}

export type Action = { type: 'event'; event: StoredEvent } | { type: 'delta'; message: unknown }

export function reduce(t: Transcript, action: Action): Transcript {
  if (action.type === 'delta') return delta(t, action.message)
  const e = action.event
  // A replay can overlap what was already seen.
  if (e.seq <= t.lastSeq) return t
  return { ...apply({ ...t }, e), lastSeq: e.seq }
}

type Obj = Record<string, unknown>

const obj = (v: unknown): Obj => (v !== null && typeof v === 'object' ? (v as Obj) : {})
const str = (v: unknown): string | undefined => (typeof v === 'string' ? v : undefined)
const num = (v: unknown): number | undefined => (typeof v === 'number' ? v : undefined)

function delta(t: Transcript, message: unknown): Transcript {
  const m = obj(message)
  // A subagent's tokens are its own business; its result shows in its tool card.
  if (m.parent_tool_use_id) return t
  const ev = obj(m.event)
  if (ev.type === 'message_start') return { ...t, streaming: '' }
  const d = obj(ev.delta)
  if (ev.type === 'content_block_delta' && d.type === 'text_delta') {
    return { ...t, streaming: t.streaming + (str(d.text) ?? '') }
  }
  return t
}

function setItems(t: Transcript, fn: (items: Item[]) => Item[]): void {
  t.items = fn(t.items)
}

/** Removes a pending resume's notice. */
function dropResume(t: Transcript) {
  if (t.items.some((i) => i.kind === 'resume')) {
    setItems(t, (items) => items.filter((i) => i.kind !== 'resume'))
  }
}

function updateUser(t: Transcript, id: number, change: Partial<Extract<Item, { kind: 'user' }>>) {
  setItems(t, (items) =>
    items.map((it) => (it.kind === 'user' && it.id === id ? { ...it, ...change } : it)),
  )
}

/** Pending permission requests die with their turn or session. */
function expirePermissions(t: Transcript) {
  setItems(t, (items) =>
    items.map((it) =>
      it.kind === 'permission' && !it.decision && !it.expired ? { ...it, expired: true } : it,
    ),
  )
}

function apply(t: Transcript, e: StoredEvent): Transcript {
  const p = obj(e.payload)
  switch (e.kind) {
    case 'user_message':
      setItems(t, (items) => [
        ...items,
        {
          kind: 'user',
          id: num(p.id) ?? 0,
          text: str(p.text) ?? '',
          createdBy: str(p.createdBy) ?? '',
          state: p.state === 'delivered' || p.state === 'failed' ? p.state : 'queued',
          attachments: (Array.isArray(p.attachments) ? p.attachments : []).flatMap((a) => {
            const r = obj(a)
            const id = num(r.id)
            return id === undefined
              ? []
              : [
                  {
                    id,
                    name: str(r.name) ?? 'file',
                    mediaType: str(r.mediaType) ?? '',
                    size: num(r.size) ?? 0,
                  },
                ]
          }),
        },
      ])
      break
    case 'message_delivered':
      updateUser(t, num(p.id) ?? 0, { state: 'delivered' })
      break
    case 'message_failed':
      updateUser(t, num(p.id) ?? 0, { state: 'failed', reason: str(p.reason) })
      break
    case 'turn_started':
      dropResume(t)
      t.turnId = num(p.id) ?? null
      t.turnStartedAt = e.createdAt
      if (p.startedBy === 'agent') {
        setItems(t, (items) => [...items, { kind: 'turn', id: num(p.id) ?? 0, startedBy: 'agent' }])
      }
      break
    case 'resume_scheduled':
      dropResume(t)
      setItems(t, (items) => [
        ...items,
        {
          kind: 'resume',
          key: e.seq,
          at: str(p.at) ?? '',
          attempt: num(p.attempt) ?? 1,
          known: p.known === true,
        },
      ])
      break
    case 'resume_cancelled':
      dropResume(t)
      break
    case 'resume_gave_up':
      dropResume(t)
      setItems(t, (items) => [
        ...items,
        {
          kind: 'notice',
          key: `n${e.seq}`,
          text: `Stopped resuming after ${num(p.attempts) ?? 0} usage limits in a row. Send a message to carry on.`,
          error: true,
        },
      ])
      break
    case 'turn_ended':
      t.turnId = null
      t.turnStartedAt = undefined
      t.streaming = ''
      expirePermissions(t)
      if (p.status === 'interrupted' || p.status === 'failed') {
        setItems(t, (items) => [
          ...items,
          {
            kind: 'turn_end',
            id: num(p.id) ?? 0,
            status: p.status as 'interrupted' | 'failed',
            reason: str(p.failureReason),
          },
        ])
      }
      break
    case 'session':
      session(t, e.seq, p)
      break
    case 'agent_state': {
      const busy = p.turn !== 'idle' || (Array.isArray(p.tasks) && p.tasks.length > 0)
      t.session = busy ? 'running' : 'idle'
      if (str(p.mode)) t.mode = str(p.mode)!
      const ids = Array.isArray(p.tasks)
        ? p.tasks.filter((x): x is string => typeof x === 'string')
        : []
      t.tasks = ids.map((id) => t.tasks.find((k) => k.id === id) ?? { id, description: id })
      break
    }
    case 'permission_request':
      setItems(t, (items) => [
        ...items,
        {
          kind: 'permission',
          id: str(p.id) ?? '',
          toolName: str(p.toolName) ?? '',
          input: obj(p.input),
          title: str(p.title),
          reason: str(p.reason),
          suggestions: Array.isArray(p.suggestions) ? p.suggestions : undefined,
          approvals: approvalSummaries(p.approvals),
        },
      ])
      break
    case 'permission_decision': {
      const answers = obj(p.answers)
      const decision: Decision = {
        allow: p.allow === true,
        by: str(p.by) ?? '',
        message: str(p.message) || undefined,
        answers: Object.keys(answers).length
          ? Object.fromEntries(Object.entries(answers).map(([k, v]) => [k, String(v)]))
          : undefined,
        mode: str(p.mode) || undefined,
        remember: p.remember === true || undefined,
      }
      setItems(t, (items) =>
        items.map((it) => (it.kind === 'permission' && it.id === p.id ? { ...it, decision } : it)),
      )
      break
    }
    case 'user_action':
      setItems(t, (items) => [
        ...items,
        {
          kind: 'handoff',
          id: str(p.id) ?? '',
          cardKind: p.kind === 'merge' ? 'merge' : undefined,
          repo: str(p.repo) || undefined,
          title: str(p.title) ?? '',
          why: str(p.why) ?? '',
          branch: str(p.branch) || undefined,
          commands: Array.isArray(p.commands)
            ? p.commands.filter((c) => typeof c === 'string')
            : [],
          expected: str(p.expected) ?? '',
        },
      ])
      break
    case 'handoff_answered': {
      const response = str(p.response)
      if (response !== 'done' && response !== 'output' && response !== 'declined') break
      const answer: HandoffAnswer = {
        response,
        text: str(p.text) || undefined,
        by: str(p.by) ?? '',
      }
      setItems(t, (items) =>
        items.map((it) => (it.kind === 'handoff' && it.id === p.id ? { ...it, answer } : it)),
      )
      break
    }
    case 'secret_request': {
      const strs = (v: unknown) =>
        Array.isArray(v) ? v.filter((x): x is string => typeof x === 'string') : []
      setItems(t, (items) => [
        ...items,
        {
          kind: 'secret',
          id: str(p.requestId) ?? '',
          repo: str(p.repo) ?? '',
          branch: str(p.branch) ?? '',
          path: str(p.path) ?? '',
          namespace: str(p.namespace) ?? '',
          names: strs(p.names),
          // Anything unexpected falls toward caution: approval, and no
          // generated value.
          keys: (Array.isArray(p.keys) ? p.keys.map(obj) : []).map((k) => ({
            name: str(k.name) ?? '',
            store: str(k.store) ?? '',
            class: k.class === 'own' ? 'own' : 'approval',
            reasons: strs(k.reasons),
            description: str(k.description) ?? '',
            kind: k.kind === 'random' ? 'random' : 'entered',
          })),
          status: str(p.status) ?? '',
        },
      ])
      break
    }
    case 'secret_decision': {
      const status = str(p.status)
      if (status !== 'pending' && status !== 'created' && status !== 'declined') break
      const by = str(p.by) || undefined
      setItems(t, (items) =>
        items.map((it) =>
          it.kind === 'secret' && it.id === p.id
            ? {
                ...it,
                status,
                ...(status === 'pending'
                  ? { approvedBy: by }
                  : { decidedBy: by, reason: str(p.reason) || undefined }),
              }
            : it,
        ),
      )
      break
    }
    case 'workspace': {
      const list = (v: unknown) => (Array.isArray(v) ? v.map(obj) : [])
      t.workspace = {
        repos: list(p.repos).map((r) => ({
          repo: str(r.repo) ?? '',
          dir: str(r.dir) ?? '',
          error: str(r.error) ?? '',
        })),
        skills: list(p.skills).map((s) => ({
          name: str(s.name) ?? '',
          repo: str(s.repo) ?? '',
          description: str(s.description) ?? '',
        })),
      }
      break
    }
    case 'thread_title':
      if (str(p.title)) t.title = str(p.title)
      break
    case 'policy_denied': {
      const command = str(obj(p.input).command)
      setItems(t, (items) => [
        ...items,
        {
          kind: 'notice',
          key: `p${e.seq}`,
          text: `Blocked ${command ? `\`${command}\`` : (str(p.toolName) ?? 'a tool call')}: ${str(p.reason) ?? str(p.rule) ?? ''}`,
          error: true,
        },
      ])
      break
    }
    case 'agent_error':
      setItems(t, (items) => [
        ...items,
        {
          kind: 'notice',
          key: `e${e.seq}`,
          text: `The agent failed: ${str(p.message) ?? ''}`,
          error: true,
        },
      ])
      break
    case 'sdk':
      sdk(t, e.seq, p)
      break
  }
  return t
}

function session(t: Transcript, seq: number, p: Obj) {
  const state = p.state
  if (state === 'starting') {
    t.session = 'starting'
    t.sessionReason = undefined
    t.tasks = []
  } else if (state === 'stopped' || state === 'crashed') {
    t.session = state
    t.sessionReason = str(p.reason)
    t.turnId = null
    t.turnStartedAt = undefined
    t.streaming = ''
    t.tasks = []
    // No session now: the thread's own mode is the one that applies.
    t.mode = ''
    expirePermissions(t)
    setItems(t, (items) => [...items, { kind: 'session', key: seq, state, reason: str(p.reason) }])
  } else if (state === 'new') {
    // A fresh session starts from its baseline context; spend and cache
    // totals are the thread's and carry on.
    t.usage = { ...t.usage, context: undefined }
    setItems(t, (items) => [...items, { kind: 'session', key: seq, state }])
  }
}

function sdk(t: Transcript, seq: number, m: Obj) {
  if (m.parent_tool_use_id) return
  if (m.truncated || m.unstorable) {
    if (m.type === 'assistant' || m.type === 'user') {
      setItems(t, (items) => [
        ...items,
        { kind: 'notice', key: `n${seq}`, text: 'A message too large to keep was left out here.' },
      ])
    }
    return
  }
  switch (m.type) {
    case 'assistant': {
      t.streaming = ''
      const u = obj(obj(m.message).usage)
      if (num(u.input_tokens) !== undefined) {
        const read = num(u.cache_read_input_tokens) ?? 0
        const write = num(u.cache_creation_input_tokens) ?? 0
        const id = str(obj(m.message).id)
        const counted = id !== undefined && id === t.usage.lastMessageId
        t.usage = {
          ...t.usage,
          context: num(u.input_tokens)! + read + write,
          cacheRead: t.usage.cacheRead + (counted ? 0 : read),
          cacheWrite: t.usage.cacheWrite + (counted ? 0 : write),
          lastMessageId: id,
        }
      }
      const content = obj(m.message).content
      if (!Array.isArray(content)) return
      content.forEach((raw, i) => {
        const b = obj(raw)
        if (b.type === 'text' && str(b.text)?.trim()) {
          setItems(t, (items) => [
            ...items,
            { kind: 'text', key: `${seq}.${i}`, text: str(b.text)! },
          ])
        } else if (b.type === 'tool_use') {
          setItems(t, (items) => [
            ...items,
            {
              kind: 'tool',
              id: str(b.id) ?? `${seq}.${i}`,
              name: str(b.name) ?? 'tool',
              input: obj(b.input),
            },
          ])
        }
      })
      break
    }
    case 'user': {
      const content = obj(m.message).content
      if (!Array.isArray(content)) return
      for (const raw of content) {
        const b = obj(raw)
        if (b.type !== 'tool_result') continue
        const result: ToolResult = { text: resultText(b.content), isError: b.is_error === true }
        setItems(t, (items) =>
          items.map((it) => {
            if (it.kind !== 'tool' || it.id !== b.tool_use_id) return it
            const images = it.name === screenshotTool ? resultImages(b.content) : []
            return { ...it, result: images.length ? { ...result, images } : result }
          }),
        )
      }
      break
    }
    case 'system':
      if ((m.subtype === 'init' || m.subtype === 'status') && str(m.permissionMode)) {
        t.mode = str(m.permissionMode)!
      }
      if (m.subtype === 'init' && Array.isArray(m.slash_commands)) {
        t.slashCommands = m.slash_commands.filter((c): c is string => typeof c === 'string')
      }
      if (m.subtype === 'background_tasks_changed' && Array.isArray(m.tasks)) {
        const described = new Map<string, string>()
        for (const raw of m.tasks) {
          const k = obj(raw)
          if (!k.ambient && str(k.task_id))
            described.set(k.task_id as string, str(k.description) ?? '')
        }
        t.tasks = [...described].map(([id, description]) => ({
          id,
          description: description || id,
        }))
      }
      break
    case 'result': {
      const windows = Object.values(obj(m.modelUsage))
        .map((mu) => num(obj(mu).contextWindow))
        .filter((w): w is number => w !== undefined)
      const next = { ...t.usage }
      if (windows.length > 0) next.window = Math.max(...windows)
      const qc = num(m.total_cost_usd)
      if (qc !== undefined) {
        const prev = next.queryCost ?? 0
        // total_cost_usd counts from the start of one SDK query; a drop means a new one.
        next.cost = (next.cost ?? 0) + (qc >= prev ? qc - prev : qc)
        next.queryCost = qc
      }
      t.usage = next
      break
    }
    case 'rate_limit_event': {
      const info = obj(m.rate_limit_info)
      const type = str(info.rateLimitType)
      if (!type) break
      let utilization = num(info.utilization)
      if (utilization !== undefined && utilization > 1) utilization /= 100
      let resetsAt = num(info.resetsAt)
      if (resetsAt !== undefined && resetsAt < 1e12) resetsAt *= 1000
      t.rateLimits = {
        ...t.rateLimits,
        [type]: { type, status: str(info.status) ?? 'allowed', utilization, resetsAt },
      }
      break
    }
  }
}

/** A tool result's content: a string, or text blocks. */
function resultText(content: unknown): string {
  if (typeof content === 'string') return content
  if (!Array.isArray(content)) return ''
  return content
    .map((b) => {
      const o = obj(b)
      return o.type === 'text' ? (str(o.text) ?? '') : o.type === 'image' ? '[image]' : ''
    })
    .filter(Boolean)
    .join('\n')
}

/** The images agent-host's attach_screenshot sent: base64 of one of the four
 * image types (no SVG), and no bigger than agent-host allows. */
const maxScreenshotBase64 = Math.ceil(3_750_000 / 3) * 4

function resultImages(content: unknown): ToolImage[] {
  if (!Array.isArray(content)) return []
  return content.flatMap((b) => {
    const o = obj(b)
    const src = obj(o.source)
    const mediaType = str(src.media_type)
    const data = str(src.data)
    if (o.type !== 'image' || src.type !== 'base64' || !mediaType || !data) return []
    if (!isImage(mediaType) || data.length > maxScreenshotBase64) return []
    if (!/^[A-Za-z0-9+/]+=*$/.test(data)) return []
    return [{ mediaType, data }]
  })
}

function approvalSummaries(v: unknown): string[] | undefined {
  if (!Array.isArray(v)) return undefined
  const out = v.flatMap((a) => {
    const s = a && typeof a === 'object' ? str((a as Record<string, unknown>).summary) : undefined
    return s ? [s] : []
  })
  return out.length ? out : undefined
}

/** What a running tool is doing, in a few words. */
const toolActivity: Record<string, string> = {
  Bash: 'Running a command',
  Read: 'Reading files',
  Grep: 'Searching',
  Glob: 'Searching',
  Edit: 'Editing files',
  MultiEdit: 'Editing files',
  Write: 'Writing a file',
  WebFetch: 'Reading the web',
  WebSearch: 'Searching the web',
  Task: 'Running a subagent',
  Agent: 'Running a subagent',
  TodoWrite: 'Updating the plan',
}

/** Whether a secret card in status is waiting for the user. */
export function secretOpen(status: string): boolean {
  return status === 'needs_approval' || status === 'pending'
}

/** What the agent is doing during a turn, for the working row; null when no
 * turn runs. A card waiting on the user comes first: nothing moves until they
 * answer it. */
export function activity(t: Transcript): string | null {
  if (t.turnId === null) return null
  const items = t.items
  // Permissions expire with their turn; a handoff never does, so only one
  // raised since the user last wrote counts.
  const since = items.findLastIndex((it) => it.kind === 'user')
  if (
    items.some(
      (it, i) =>
        (it.kind === 'permission' && !it.decision && !it.expired) ||
        (it.kind === 'handoff' && !it.answer && i > since) ||
        (it.kind === 'secret' && secretOpen(it.status) && i > since),
    )
  )
    return 'Waiting for you'
  const running = items.findLast((it) => it.kind === 'tool' && !it.result)
  if (running?.kind === 'tool') return toolActivity[running.name] ?? `Using ${running.name}`
  if (t.streaming) return 'Writing'
  return 'Thinking'
}
