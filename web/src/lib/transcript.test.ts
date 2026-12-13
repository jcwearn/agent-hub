import { describe, expect, it } from 'vitest'
import {
  activity,
  emptyTranscript,
  reduce,
  screenshotTool,
  type Action,
  type StoredEvent,
  type Transcript,
} from './transcript'

let seq = 0
function ev(kind: string, payload: unknown, at?: number): Action {
  seq = at ?? seq + 1
  const event: StoredEvent = { seq, kind, payload, createdAt: '2026-12-07T12:00:00Z' }
  return { type: 'event', event }
}

const fold = (...actions: Action[]): Transcript => actions.reduce(reduce, emptyTranscript)

const deltaText = (text: string): Action => ({
  type: 'delta',
  message: {
    type: 'stream_event',
    parent_tool_use_id: null,
    event: { type: 'content_block_delta', index: 0, delta: { type: 'text_delta', text } },
  },
})

describe('transcript', () => {
  it('streams deltas, then replaces them with the complete message', () => {
    seq = 0
    let t = fold(
      ev('turn_started', { id: 1, startedBy: 'user' }),
      { type: 'delta', message: { type: 'stream_event', event: { type: 'message_start' } } },
      deltaText('Hel'),
      deltaText('lo'),
    )
    expect(t.streaming).toBe('Hello')
    expect(t.items).toEqual([])

    t = reduce(
      t,
      ev('sdk', { type: 'assistant', message: { content: [{ type: 'text', text: 'Hello.' }] } }),
    )
    expect(t.streaming).toBe('')
    expect(t.items).toEqual([{ kind: 'text', key: `${seq}.0`, text: 'Hello.' }])
  })

  it("ignores a subagent's deltas", () => {
    const t = fold({
      type: 'delta',
      message: {
        parent_tool_use_id: 'toolu_1',
        event: { type: 'content_block_delta', delta: { type: 'text_delta', text: 'x' } },
      },
    })
    expect(t.streaming).toBe('')
  })

  it('folds each stored event once, however often it is replayed', () => {
    seq = 0
    const a = ev('user_message', { id: 1, text: 'hi', state: 'queued', createdBy: 'me' })
    const b = ev('message_delivered', { id: 1 })
    const once = fold(a, b)
    const twice = fold(a, b, a, b)
    expect(twice).toEqual(once)
    expect(once.lastSeq).toBe(2)
    expect(once.items).toHaveLength(1)
  })

  it("keeps a message's attachments, dropping malformed ones", () => {
    seq = 0
    const t = fold(
      ev('user_message', {
        id: 1,
        text: '',
        state: 'queued',
        createdBy: 'me',
        attachments: [{ id: 7, name: 'shot.png', mediaType: 'image/png', size: 3 }, { name: 'x' }],
      }),
      ev('user_message', { id: 2, text: 'old', state: 'queued', createdBy: 'me' }),
    )
    expect(t.items.map((i) => (i.kind === 'user' ? i.attachments : null))).toEqual([
      [{ id: 7, name: 'shot.png', mediaType: 'image/png', size: 3 }],
      [],
    ])
  })

  it('moves a message from queued to delivered, or to failed with the reason', () => {
    seq = 0
    let t = fold(
      ev('user_message', { id: 1, text: 'one', state: 'queued', createdBy: 'me' }),
      ev('user_message', { id: 2, text: 'two', state: 'queued', createdBy: 'me' }),
    )
    expect(t.items.map((i) => i.kind === 'user' && i.state)).toEqual(['queued', 'queued'])
    t = reduce(t, ev('message_delivered', { id: 1 }))
    t = reduce(t, ev('message_failed', { id: 2, reason: 'every session is busy' }))
    expect(t.items).toMatchObject([
      { kind: 'user', id: 1, state: 'delivered' },
      { kind: 'user', id: 2, state: 'failed', reason: 'every session is busy' },
    ])
  })

  it('marks turns the agent started, and not the user’s', () => {
    seq = 0
    const t = fold(
      ev('turn_started', { id: 1, startedBy: 'user' }),
      ev('turn_ended', { id: 1, status: 'completed' }),
      ev('turn_started', { id: 2, startedBy: 'agent' }),
    )
    expect(t.items).toEqual([{ kind: 'turn', id: 2, startedBy: 'agent' }])
    expect(t.turnId).toBe(2)
  })

  it('records an interrupted or failed turn', () => {
    seq = 0
    const t = fold(
      ev('turn_started', { id: 1, startedBy: 'user' }),
      ev('turn_ended', { id: 1, status: 'interrupted' }),
      ev('turn_started', { id: 2, startedBy: 'user' }),
      ev('turn_ended', { id: 2, status: 'failed', failureReason: 'error_max_turns' }),
    )
    expect(t.turnId).toBeNull()
    expect(t.items).toEqual([
      { kind: 'turn_end', id: 1, status: 'interrupted', reason: undefined },
      { kind: 'turn_end', id: 2, status: 'failed', reason: 'error_max_turns' },
    ])
  })

  it('shows a pending resume until the next turn, a cancel or giving up', () => {
    seq = 0
    const at = '2026-12-10T21:05:00Z'
    const scheduled = fold(
      ev('turn_ended', { id: 1, status: 'failed', failureReason: 'rate_limit_error' }),
      ev('resume_scheduled', { at, attempt: 1, known: false }),
      ev('resume_scheduled', { at, attempt: 1, known: true }),
    )
    expect(scheduled.items.filter((i) => i.kind === 'resume')).toEqual([
      { kind: 'resume', key: 3, at, attempt: 1, known: true },
    ])
    seq = 0
    const resumed = fold(
      ev('resume_scheduled', { at, attempt: 1, known: true }),
      ev('turn_started', { id: 2, startedBy: 'user' }),
    )
    expect(resumed.items.some((i) => i.kind === 'resume')).toBe(false)
    seq = 0
    const cancelled = fold(ev('resume_scheduled', { at, attempt: 2 }), ev('resume_cancelled', {}))
    expect(cancelled.items).toEqual([])
    seq = 0
    const gaveUp = fold(
      ev('resume_scheduled', { at, attempt: 8 }),
      ev('resume_gave_up', { attempts: 8 }),
    )
    expect(gaveUp.items).toEqual([
      {
        kind: 'notice',
        key: 'n2',
        text: 'Stopped resuming after 8 usage limits in a row. Send a message to carry on.',
        error: true,
      },
    ])
  })

  it('pairs tool calls with their results', () => {
    seq = 0
    const t = fold(
      ev('sdk', {
        type: 'assistant',
        message: {
          content: [{ type: 'tool_use', id: 'toolu_1', name: 'Bash', input: { command: 'ls' } }],
        },
      }),
      ev('sdk', {
        type: 'user',
        message: {
          content: [
            {
              type: 'tool_result',
              tool_use_id: 'toolu_1',
              content: [{ type: 'text', text: 'a\nb' }],
            },
          ],
        },
      }),
    )
    expect(t.items).toEqual([
      {
        kind: 'tool',
        id: 'toolu_1',
        name: 'Bash',
        input: { command: 'ls' },
        result: { text: 'a\nb', isError: false },
      },
    ])
  })

  it("keeps attach_screenshot's images, and only safe ones", () => {
    seq = 0
    const img = (media_type: string, data = 'iVBORw0KGgo=') => ({
      type: 'image',
      source: { type: 'base64', media_type, data },
    })
    const call = (id: string, name: string, content: unknown[]) => [
      ev('sdk', {
        type: 'assistant',
        message: { content: [{ type: 'tool_use', id, name, input: { path: 'a.png' } }] },
      }),
      ev('sdk', {
        type: 'user',
        message: { content: [{ type: 'tool_result', tool_use_id: id, content }] },
      }),
    ]
    const t = fold(
      ...call('t1', screenshotTool, [img('image/png'), { type: 'text', text: 'shown' }]),
      ...call('t2', screenshotTool, [img('image/svg+xml'), img('image/png', 'x"><script>')]),
      ...call('t3', 'Read', [img('image/png')]),
    )
    const results = t.items.map((item) => (item.kind === 'tool' ? item.result : undefined))
    expect(results[0]).toEqual({
      text: '[image]\nshown',
      isError: false,
      images: [{ mediaType: 'image/png', data: 'iVBORw0KGgo=' }],
    })
    expect(results[1]).toEqual({ text: '[image]\n[image]', isError: false })
    expect(results[2]).toEqual({ text: '[image]', isError: false })
  })

  it('tracks permission requests, decisions, and expiry when the turn ends', () => {
    seq = 0
    let t = fold(
      ev('turn_started', { id: 1, startedBy: 'user' }),
      ev('permission_request', { id: 'r1', toolName: 'Bash', input: { command: 'make' } }),
      ev('permission_request', { id: 'r2', toolName: 'Bash', input: { command: 'rm' } }),
      ev('permission_decision', { id: 'r1', allow: true, by: 'me', message: '' }),
    )
    expect(t.items).toMatchObject([
      { kind: 'permission', id: 'r1', decision: { allow: true, by: 'me' } },
      { kind: 'permission', id: 'r2' },
    ])
    t = reduce(t, ev('turn_ended', { id: 1, status: 'completed' }))
    expect(t.items[1]).toMatchObject({ id: 'r2', expired: true })
    expect(t.items[0]).not.toHaveProperty('expired')
  })

  it('keeps the GitHub actions a card asks to approve', () => {
    const t = fold(
      ev('permission_request', {
        id: 'p',
        toolName: 'Bash',
        input: { command: 'git push' },
        approvals: [
          {
            action: 'push',
            repo: 'octo/app',
            target: 'refs/heads/main',
            summary: 'push to main in octo/app',
          },
          { action: 'close' },
        ],
      }),
      ev('permission_request', { id: 'q', toolName: 'Bash', input: {}, approvals: [] }),
    )
    expect(t.items[0]).toMatchObject({ approvals: ['push to main in octo/app'] })
    expect(t.items[1]).toMatchObject({ approvals: undefined })
  })

  it('marks merge cards with their repo', () => {
    seq = 0
    const t = fold(
      ev('user_action', {
        id: 'm1',
        title: 'Merge',
        why: 'w',
        branch: 'agent/fix',
        commands: [],
        expected: 'merged',
        kind: 'merge',
        repo: 'octo/app',
      }),
      ev('user_action', {
        id: 'h1',
        title: 'x',
        why: '',
        commands: [],
        expected: '',
        kind: 'action',
        repo: '',
      }),
    )
    const [merge, action] = t.items.filter((x) => x.kind === 'handoff')
    expect(merge).toMatchObject({ cardKind: 'merge', repo: 'octo/app', branch: 'agent/fix' })
    expect(action).toMatchObject({ cardKind: undefined, repo: undefined })
  })

  it('keeps handoff cards open across turns until they are answered', () => {
    seq = 0
    const t = fold(
      ev('turn_started', { id: 1, startedBy: 'user' }),
      ev('user_action', {
        id: 'h1',
        title: 'Apply the CRD',
        why: 'no access',
        branch: '',
        commands: ['kubectl apply -f crd.yaml', 7],
        expected: 'created',
      }),
      ev('turn_ended', { id: 1, status: 'completed' }),
    )
    expect(t.items).toContainEqual({
      kind: 'handoff',
      id: 'h1',
      title: 'Apply the CRD',
      why: 'no access',
      branch: undefined,
      commands: ['kubectl apply -f crd.yaml'],
      expected: 'created',
    })
    const done = reduce(
      t,
      ev('handoff_answered', { id: 'h1', response: 'output', text: 'ok', by: 'me' }),
    )
    expect(done.items.find((i) => i.kind === 'handoff')).toMatchObject({
      answer: { response: 'output', text: 'ok', by: 'me' },
    })
  })

  it('builds a secret card from its stored row, and moves it on with each decision', () => {
    seq = 0
    const t = fold(
      ev('secret_request', {
        id: 41,
        requestId: 's1',
        threadId: 1,
        repo: 'example/infra',
        branch: 'agent/demo',
        path: 'apps/demo/externalsecret.yaml',
        namespace: 'demo',
        names: ['demo-app', 3],
        keys: [
          {
            name: 'demo.demo-app.A',
            store: 'bitwarden',
            class: 'own',
            description: 'a',
            kind: 'random',
          },
          {
            name: 'demo.demo-app.B',
            store: 'bitwarden',
            class: 'weird',
            reasons: ['r'],
            kind: 'x',
          },
        ],
        status: 'needs_approval',
      }),
    )
    expect(t.items).toEqual([
      {
        kind: 'secret',
        id: 's1',
        repo: 'example/infra',
        branch: 'agent/demo',
        path: 'apps/demo/externalsecret.yaml',
        namespace: 'demo',
        names: ['demo-app'],
        keys: [
          {
            name: 'demo.demo-app.A',
            store: 'bitwarden',
            class: 'own',
            reasons: [],
            description: 'a',
            kind: 'random',
          },
          // Unknown class and kind fall toward caution.
          {
            name: 'demo.demo-app.B',
            store: 'bitwarden',
            class: 'approval',
            reasons: ['r'],
            description: '',
            kind: 'entered',
          },
        ],
        status: 'needs_approval',
      },
    ])
    // secret_decision's id is the request id; the row's numeric id is not.
    let d = reduce(
      t,
      ev('secret_decision', { id: 41, response: 'approve', status: 'pending', by: 'me' }),
    )
    expect(d.items[0]).toMatchObject({ status: 'needs_approval' })
    d = reduce(
      t,
      ev('secret_decision', { id: 's1', response: 'approve', status: 'pending', by: 'me' }),
    )
    expect(d.items[0]).toMatchObject({ status: 'pending', approvedBy: 'me' })
    expect(reduce(d, ev('secret_decision', { id: 's1', status: 'bogus' })).items[0]).toMatchObject({
      status: 'pending',
    })
    d = reduce(
      d,
      ev('secret_decision', {
        id: 's1',
        response: 'declined',
        status: 'declined',
        by: 'you',
        reason: 'not_now',
      }),
    )
    expect(d.items[0]).toMatchObject({
      status: 'declined',
      approvedBy: 'me',
      decidedBy: 'you',
      reason: 'not_now',
    })
  })

  it('records what a decision carried, and the mode the session reports', () => {
    seq = 0
    let t = fold(
      ev('sdk', { type: 'system', subtype: 'init', permissionMode: 'plan' }),
      ev('permission_request', {
        id: 'q',
        toolName: 'AskUserQuestion',
        input: {},
        suggestions: [{ type: 'addRules' }],
      }),
      ev('permission_decision', {
        id: 'q',
        allow: true,
        by: 'me',
        answers: { 'Which?': 'a' },
        mode: 'acceptEdits',
        remember: true,
      }),
    )
    expect(t.mode).toBe('plan')
    expect(t.items[0]).toMatchObject({
      suggestions: [{ type: 'addRules' }],
      decision: { allow: true, answers: { 'Which?': 'a' }, mode: 'acceptEdits', remember: true },
    })
    t = reduce(t, ev('agent_state', { turn: 'running', tasks: [], mode: 'acceptEdits' }))
    expect(t.mode).toBe('acceptEdits')
    t = reduce(t, ev('agent_state', { turn: 'idle', tasks: [] }))
    expect(t.mode).toBe('acceptEdits')
    t = reduce(
      t,
      ev('sdk', { type: 'system', subtype: 'status', status: null, permissionMode: 'default' }),
    )
    expect(t.mode).toBe('default')
  })

  it('keeps the answers a deny carried ("chat about this")', () => {
    seq = 0
    const t = fold(
      ev('permission_request', { id: 'q', toolName: 'AskUserQuestion', input: {} }),
      ev('permission_decision', {
        id: 'q',
        allow: false,
        by: 'me',
        message: 'Talk it over',
        answers: { 'Which?': 'a' },
      }),
    )
    expect(t.items[0]).toMatchObject({
      decision: { allow: false, message: 'Talk it over', answers: { 'Which?': 'a' } },
    })
  })

  it("forgets the reported mode when the session ends, so the thread's shows", () => {
    for (const state of ['stopped', 'crashed']) {
      let t = reduce(emptyTranscript, ev('agent_state', { turn: 'idle', tasks: [], mode: 'plan' }))
      expect(t.mode).toBe('plan')
      t = reduce(t, ev('session', { state }))
      expect(t.mode).toBe('')
    }
  })

  it('shows a policy refusal as a notice', () => {
    seq = 0
    const t = fold(
      ev('policy_denied', {
        toolName: 'Bash',
        input: { command: 'gh pr merge 1' },
        rule: 'gh-pr-merge',
        reason: 'agent-hub policy: agents never merge pull requests.',
      }),
    )
    expect(t.items).toEqual([
      {
        kind: 'notice',
        key: 'p1',
        text: 'Blocked `gh pr merge 1`: agent-hub policy: agents never merge pull requests.',
        error: true,
      },
    ])
  })

  it('follows the session through start, work, idle and a crash', () => {
    seq = 0
    let t = fold(ev('session', { session: 1, state: 'starting' }))
    expect(t.session).toBe('starting')
    t = reduce(t, ev('agent_state', { turn: 'running', tasks: [] }))
    expect(t.session).toBe('running')
    t = reduce(
      t,
      ev('sdk', {
        type: 'system',
        subtype: 'background_tasks_changed',
        tasks: [
          { task_id: 't1', description: 'npm test --watch' },
          { task_id: 't2', description: 'a watcher', ambient: true },
        ],
      }),
    )
    t = reduce(t, ev('agent_state', { turn: 'idle', tasks: ['t1'] }))
    expect(t.session).toBe('running')
    expect(t.tasks).toEqual([{ id: 't1', description: 'npm test --watch' }])
    t = reduce(t, ev('agent_state', { turn: 'idle', tasks: [] }))
    expect(t.session).toBe('idle')
    t = reduce(t, ev('session', { session: 1, state: 'crashed', reason: 'OOMKilled' }))
    expect(t.session).toBe('crashed')
    expect(t.items.at(-1)).toEqual({
      kind: 'session',
      key: seq,
      state: 'crashed',
      reason: 'OOMKilled',
    })
  })

  it('keeps the latest rate limit per window, in milliseconds and fractions', () => {
    seq = 0
    const t = fold(
      ev('sdk', {
        type: 'rate_limit_event',
        rate_limit_info: {
          status: 'allowed',
          rateLimitType: 'five_hour',
          utilization: 0.2,
          resetsAt: 1_800_000_000,
        },
      }),
      ev('sdk', {
        type: 'rate_limit_event',
        rate_limit_info: { status: 'allowed_warning', rateLimitType: 'five_hour', utilization: 85 },
      }),
    )
    expect(t.rateLimits.five_hour).toEqual({
      type: 'five_hour',
      status: 'allowed_warning',
      utilization: 0.85,
      resetsAt: undefined,
    })
    const first = fold(
      ev('sdk', {
        type: 'rate_limit_event',
        rate_limit_info: { rateLimitType: 'seven_day', resetsAt: 1_800_000_000 },
      }),
    )
    expect(first.rateLimits.seven_day.resetsAt).toBe(1_800_000_000_000)
  })

  it('stands a notice in for a message too large to store', () => {
    seq = 0
    const t = fold(ev('sdk', { type: 'user', truncated: true, bytes: 5_000_000 }))
    expect(t.items[0]).toMatchObject({ kind: 'notice' })
  })

  it('keeps the slash commands from init and the workspace as last reported', () => {
    seq = 0
    const t = fold(
      ev('sdk', {
        type: 'system',
        subtype: 'init',
        permissionMode: 'default',
        slash_commands: ['compact', 'review', 7],
      }),
      ev('workspace', {
        repos: [{ repo: 'octo/app', dir: 'app', error: '' }],
        skills: [{ name: 'app-deploy', repo: 'octo/app', description: 'Deploys' }],
      }),
      ev('workspace', {
        repos: [
          { repo: 'octo/app', dir: 'app', error: '' },
          { repo: 'octo/gone', dir: '', error: 'clone failed' },
        ],
        skills: [],
      }),
    )
    expect(t.slashCommands).toEqual(['compact', 'review'])
    expect(t.workspace.repos.map((r) => r.error)).toEqual(['', 'clone failed'])
    expect(t.workspace.skills).toEqual([])
    expect(t.items).toEqual([])
  })
})

describe('activity', () => {
  const started = () => ev('turn_started', { id: 1, startedBy: 'user' })
  const toolUse = (id: string, name: string) =>
    ev('sdk', {
      type: 'assistant',
      message: { content: [{ type: 'tool_use', id, name, input: {} }] },
    })
  const toolResult = (id: string) =>
    ev('sdk', {
      type: 'user',
      message: { content: [{ type: 'tool_result', tool_use_id: id, content: 'ok' }] },
    })

  it('is null with no turn, and Thinking at its start', () => {
    seq = 0
    expect(activity(fold())).toBeNull()
    const t = fold(started())
    expect(activity(t)).toBe('Thinking')
    expect(t.turnStartedAt).toBe('2026-12-07T12:00:00Z')
  })

  it('names the running tool, then Writing while text streams', () => {
    seq = 0
    let t = fold(started(), toolUse('a', 'Bash'))
    expect(activity(t)).toBe('Running a command')
    t = fold(started(), toolUse('a', 'mcp__x__y'))
    expect(activity(t)).toBe('Using mcp__x__y')
    t = reduce(reduce(t, toolResult('a')), deltaText('Done'))
    expect(activity(t)).toBe('Writing')
  })

  it('waits for the user while a card is open, and clears when the turn ends', () => {
    seq = 0
    let t = fold(started(), ev('permission_request', { id: 'p1', toolName: 'Bash', input: {} }))
    expect(activity(t)).toBe('Waiting for you')
    t = reduce(t, ev('turn_ended', { id: 1, status: 'completed' }))
    expect(activity(t)).toBeNull()
    expect(t.turnStartedAt).toBeUndefined()
  })

  it('ignores an unanswered handoff from before the last message', () => {
    seq = 0
    const t = fold(
      ev('user_action', { id: 'h1', title: 'x', why: '', commands: [], expected: '' }),
      ev('user_message', { id: 2, text: 'moving on', createdBy: 'u' }),
      started(),
    )
    expect(activity(t)).toBe('Thinking')
  })

  it('waits for the user while a secret card raised since their last message is open', () => {
    seq = 0
    let t = fold(started(), ev('secret_request', { requestId: 's1', keys: [], status: 'pending' }))
    expect(activity(t)).toBe('Waiting for you')
    t = reduce(t, ev('secret_decision', { id: 's1', status: 'created', by: 'me' }))
    expect(activity(t)).toBe('Thinking')
  })
})

describe('thread_title', () => {
  it('records the title the controller gave the thread', () => {
    seq = 0
    expect(fold().title).toBeUndefined()
    expect(fold(ev('thread_title', { title: 'Fix the login test' })).title).toBe(
      'Fix the login test',
    )
  })
})

describe('usage', () => {
  const assistant = (
    input: number,
    read: number,
    write: number,
    parent?: string,
    id?: string,
  ): Action =>
    ev('sdk', {
      type: 'assistant',
      parent_tool_use_id: parent ?? null,
      message: {
        id,
        content: [],
        usage: {
          input_tokens: input,
          cache_read_input_tokens: read,
          cache_creation_input_tokens: write,
        },
      },
    })
  const result = (cost: number, read: number, write: number): Action =>
    ev('sdk', {
      type: 'result',
      subtype: 'success',
      total_cost_usd: cost,
      usage: { cache_read_input_tokens: read, cache_creation_input_tokens: write },
      modelUsage: { a: { contextWindow: 200_000 }, b: { contextWindow: 1_000_000 } },
    })

  it('takes context from the last main-thread message and ignores subagents', () => {
    const t = fold(assistant(10, 1000, 200), assistant(5, 90_000, 9_000, 'toolu_1'))
    expect(t.usage.context).toBe(1210)
  })

  it('takes the window from modelUsage', () => {
    const t = fold(result(0.5, 100, 10), result(0.8, 50, 5))
    expect(t.usage.window).toBe(1_000_000)
  })

  it('sums cache totals from messages as they arrive, not from results', () => {
    const t = fold(
      assistant(1, 100, 10, undefined, 'msg_1'),
      assistant(1, 100, 10, undefined, 'msg_1'),
      assistant(1, 90_000, 9_000, 'toolu_1', 'msg_sub'),
      assistant(1, 120, 5, undefined, 'msg_2'),
      result(0.5, 220, 15),
    )
    expect(t.usage.cacheRead).toBe(220)
    expect(t.usage.cacheWrite).toBe(15)
  })

  it('sums cost across SDK queries, whose totals restart from zero', () => {
    const t = fold(result(0.5, 0, 0), result(0.8, 0, 0), result(0.2, 0, 0))
    expect(t.usage.cost).toBeCloseTo(1.0)
  })

  it('starts context over at a new session, keeping cost and cache totals', () => {
    const t = fold(
      assistant(10, 90_000, 2_000),
      result(0.8, 100, 10),
      ev('session', { state: 'new' }),
    )
    expect(t.usage.context).toBeUndefined()
    expect(t.usage.window).toBe(1_000_000)
    expect(t.usage.cost).toBeCloseTo(0.8)
    expect(t.usage.cacheRead).toBe(90_000)
    expect(t.items.at(-1)).toMatchObject({ kind: 'session', state: 'new' })
    expect(t.session).not.toBe('stopped')
  })
})
