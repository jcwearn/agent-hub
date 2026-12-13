import { test } from 'node:test'
import assert from 'node:assert/strict'
import type {
  CanUseTool,
  Options,
  SDKMessage,
  SDKUserMessage,
  query,
} from '@anthropic-ai/claude-agent-sdk'
import {
  type Git,
  Host,
  type HostOptions,
  repoFromURL,
  resolveApprovals,
  sessionSettings,
} from './host.ts'
import type { Checkout } from './workspace.ts'
import type { Outgoing } from './relay.ts'

/** A stand-in for the SDK: the test pushes messages out and pulls prompts in. */
class FakeQuery {
  calls: string[] = []
  options!: Options
  /** Every query's options, in order: a restart makes a second. */
  started: Options[] = []
  prompt!: AsyncIterator<SDKUserMessage>
  #out: (SDKMessage | null)[] = []
  #wake: (() => void) | null = null

  query = ((params: { prompt: AsyncIterable<SDKUserMessage>; options: Options }) => {
    this.options = params.options
    this.started.push(params.options)
    this.prompt = params.prompt[Symbol.asyncIterator]()
    return {
      close: () => {
        this.calls.push('close')
        this.end()
      },
      reloadSkills: async () => void this.calls.push('reloadSkills'),
      [Symbol.asyncIterator]: () => this.#stream(),
      interrupt: async () => void this.calls.push('interrupt'),
      stopTask: async (id: string) => void this.calls.push(`stopTask ${id}`),
      setModel: async (m?: string) => void this.calls.push(`setModel ${m}`),
      setPermissionMode: async (m: string) => void this.calls.push(`setPermissionMode ${m}`),
    }
  }) as unknown as typeof query

  async *#stream(): AsyncGenerator<SDKMessage> {
    for (;;) {
      const m = this.#out.shift()
      if (m === null) return
      if (m) {
        yield m
        continue
      }
      await new Promise<void>((r) => (this.#wake = r))
    }
  }

  emit(...msgs: object[]): void {
    this.#out.push(...(msgs as SDKMessage[]))
    this.#wake?.()
  }
  end(): void {
    this.#out.push(null)
    this.#wake?.()
  }
  get canUseTool(): CanUseTool {
    return this.options.canUseTool!
  }
}

function harness(resume?: string, git?: Git, extra: Partial<HostOptions> = {}) {
  const fake = new FakeQuery()
  const sent: Outgoing[] = []
  const saved: string[] = []
  const host = new Host({
    query: fake.query,
    options: { cwd: '/workspace' },
    resume,
    send: (f) => sent.push(f),
    saveSessionId: (id) => saved.push(id),
    git,
    log: () => {},
    ...extra,
  })
  const done = host.run()
  return { fake, host, sent, saved, done }
}

const tick = () => new Promise((r) => setImmediate(r))

test("a user frame reaches the SDK's prompt stream and is reported delivered", async () => {
  const { fake, host, sent, done } = harness()
  await host.handle({ type: 'user', messageId: 7, text: 'hello' })
  const next = await fake.prompt.next()
  assert.deepEqual(next.value, {
    type: 'user',
    message: { role: 'user', content: 'hello' },
    parent_tool_use_id: null,
  })
  assert.deepEqual(sent, [
    { type: 'delivered', messageId: 7 },
    { type: 'state', turn: 'running', tasks: [], mode: 'default' },
  ])
  fake.end()
  await done
})

test('a message with attachments reaches the SDK as the content the builder makes', async () => {
  const built: unknown[] = []
  const { fake, host, sent, done } = harness(undefined, undefined, {
    content: async (messageId, text, refs) => {
      built.push([messageId, text, refs.map((r) => r.id)])
      return [{ type: 'text', text: `${text} + ${refs.length} files` }]
    },
  })
  await host.handle({
    type: 'user',
    messageId: 9,
    text: 'look',
    attachments: [{ id: 1, name: 'a.png', mediaType: 'image/png', size: 3 }],
  })
  const next = await fake.prompt.next()
  assert.deepEqual(content(next), [{ type: 'text', text: 'look + 1 files' }])
  assert.deepEqual(built, [[9, 'look', [1]]])
  assert.deepEqual(sent[0], { type: 'delivered', messageId: 9 })
  fake.end()
  await done
})

test('a failing builder still delivers the message, saying the files are missing', async () => {
  const { fake, host, done } = harness(undefined, undefined, {
    content: async () => {
      throw new Error('disk full')
    },
  })
  await host.handle({
    type: 'user',
    messageId: 9,
    text: 'look',
    attachments: [{ id: 1, name: 'a.png', mediaType: 'image/png', size: 3 }],
  })
  assert.match(
    content(await fake.prompt.next()) as unknown as string,
    /^look\n\n\(agent-hub could not attach .*disk full/,
  )
  fake.end()
  await done
})

test('a files frame is answered on the side with its id', async () => {
  const { fake, host, sent, done } = harness(undefined, undefined, {
    files: {
      answer: async (f) =>
        f.path === 'app' ? { result: { path: 'app', entries: [] } } : { error: 'outside' },
    },
  })
  await host.handle({ type: 'files', id: 'a', op: 'fs_list', path: 'app' })
  await host.handle({ type: 'files', id: 'b', op: 'fs_list', path: '..' })
  await tick()
  assert.deepEqual(sent, [
    { type: 'files_result', id: 'a', result: { path: 'app', entries: [] } },
    { type: 'files_result', id: 'b', error: 'outside' },
  ])
  fake.end()
  await done
})

test('a message sent again (after a reconnect) reaches the SDK once', async () => {
  const { fake, host, sent, done } = harness()
  await host.handle({ type: 'user', messageId: 1, text: 'a' })
  await host.handle({ type: 'user', messageId: 1, text: 'a' })
  await fake.prompt.next()
  await host.handle({ type: 'user', messageId: 1, text: 'a' })
  await host.handle({ type: 'user', messageId: 2, text: 'b' })
  const next = await fake.prompt.next()
  assert.equal((next.value as { message: { content: string } }).message.content, 'b')
  assert.deepEqual(
    sent.filter((f) => f.type === 'delivered').map((f) => (f as { messageId: number }).messageId),
    [1, 2],
  )
  fake.end()
  await done
})

test('messages queued before the SDK pulls are delivered in order, one pull each', async () => {
  const { fake, host, sent, done } = harness()
  await host.handle({ type: 'user', messageId: 1, text: 'a' })
  await host.handle({ type: 'user', messageId: 2, text: 'b' })
  await fake.prompt.next()
  assert.deepEqual(
    sent.filter((f) => f.type === 'delivered'),
    [{ type: 'delivered', messageId: 1 }],
  )
  await fake.prompt.next()
  assert.deepEqual(
    sent.filter((f) => f.type === 'delivered').map((f) => (f as { messageId: number }).messageId),
    [1, 2],
  )
  fake.end()
  await done
})

test('forwards SDK messages, splitting deltas out, and saves the session id', async () => {
  const { fake, sent, saved, done } = harness()
  fake.emit(
    { type: 'system', subtype: 'init', session_id: 's-1' },
    { type: 'stream_event', event: {} },
    { type: 'assistant', message: {} },
  )
  fake.end()
  await done
  assert.deepEqual(saved, ['s-1'])
  assert.deepEqual(
    sent.map((f) => f.type),
    ['sdk', 'delta', 'sdk'],
  )
})

test('a refused Bash command is denied with its reason and reported', async () => {
  const { fake, sent } = harness()
  const [matcher] = fake.options.hooks!.PreToolUse!
  assert.equal(matcher!.matcher, 'Bash')
  const hook = matcher!.hooks[0]!
  const call = (command: string) =>
    hook(
      {
        hook_event_name: 'PreToolUse',
        tool_name: 'Bash',
        tool_input: { command },
        tool_use_id: 't1',
      } as never,
      't1',
      { signal: new AbortController().signal },
    )

  assert.deepEqual(await call('git status'), {})
  assert.equal(sent.length, 0)

  const out = (await call('cd x && gh pr merge 1')) as {
    hookSpecificOutput: { permissionDecision: string; permissionDecisionReason: string }
  }
  assert.equal(out.hookSpecificOutput.permissionDecision, 'deny')
  assert.match(out.hookSpecificOutput.permissionDecisionReason, /never merge/)
  assert.deepEqual(sent, [
    {
      type: 'policy_denied',
      toolName: 'Bash',
      input: { command: 'cd x && gh pr merge 1' },
      rule: 'gh-pr-merge',
      reason: out.hookSpecificOutput.permissionDecisionReason,
    },
  ])
  assert.ok(fake.options.managedSettings?.permissions?.deny?.includes('Bash(gh pr merge *)'))
  // Plan mode needs auto mode available to run read-only checks without asking.
  assert.equal((fake.options.managedSettings as Record<string, unknown>).disableAutoMode, undefined)
  fake.end()
})

// The owner's commits and PRs carry no Claude trailer, footer or session link.
test('session settings turn off commit and PR attribution', () => {
  assert.deepEqual(sessionSettings.attribution, { commit: '', pr: '', sessionUrl: false })
})

test('passes the resume id and its own canUseTool to the SDK', () => {
  const { fake } = harness('s-0')
  assert.equal(fake.options.resume, 's-0')
  assert.equal(fake.options.cwd, '/workspace')
  assert.equal(typeof fake.options.canUseTool, 'function')
  fake.end()
})

test('turn state follows the SDK once it reports it, and tasks follow background_tasks_changed', async () => {
  const { fake, host, sent, done } = harness()
  const states = () => sent.filter((f) => f.type === 'state')

  await host.handle({ type: 'user', messageId: 1, text: 'go' })
  await fake.prompt.next()
  fake.emit({ type: 'result', subtype: 'success' })
  await tick()
  // Without session_state_changed, a result ends the turn.
  assert.deepEqual(states().at(-1), { type: 'state', turn: 'idle', tasks: [], mode: 'default' })

  fake.emit(
    { type: 'system', subtype: 'session_state_changed', state: 'running' },
    {
      type: 'system',
      subtype: 'background_tasks_changed',
      tasks: [
        { task_id: 't1', task_type: 'local_bash', description: 'sleep' },
        { task_id: 'w1', task_type: 'monitor', description: 'watch', ambient: true },
      ],
    },
    { type: 'result', subtype: 'success' },
  )
  await tick()
  // Once the SDK reports state, a result alone no longer means idle.
  assert.deepEqual(states().at(-1), {
    type: 'state',
    turn: 'running',
    tasks: ['t1'],
    mode: 'default',
  })

  fake.emit({ type: 'system', subtype: 'session_state_changed', state: 'idle' })
  fake.emit({ type: 'system', subtype: 'session_state_changed', state: 'idle' })
  fake.end()
  await done
  assert.deepEqual(states().at(-1), { type: 'state', turn: 'idle', tasks: ['t1'], mode: 'default' })
  assert.equal(
    states().filter((s) => s.type === 'state' && s.turn === 'idle').length,
    2,
    'unchanged state is not resent',
  )
})

test('a permission request parks until the decision arrives', async () => {
  const { fake, host, sent } = harness()
  const signal = new AbortController().signal
  const pending = fake.canUseTool('Bash', { command: 'ls' }, {
    signal,
    toolUseID: 'tu1',
    title: 'Run ls',
  } as never)
  const req = sent.find((f) => f.type === 'permission_request') as {
    id: string
    toolName: string
    title: string
  }
  assert.equal(req.toolName, 'Bash')
  assert.equal(req.title, 'Run ls')

  await host.handle({ type: 'permission_decision', id: 'unknown', allow: true })
  await host.handle({ type: 'permission_decision', id: req.id, allow: true })
  assert.deepEqual(await pending, { behavior: 'allow', updatedInput: { command: 'ls' } })

  const denied = fake.canUseTool('Bash', { command: 'rm x' }, { signal, toolUseID: 'tu2' } as never)
  const req2 = sent.filter((f) => f.type === 'permission_request').at(-1) as { id: string }
  await host.handle({ type: 'permission_decision', id: req2.id, allow: false })
  assert.deepEqual(await denied, { behavior: 'deny', message: 'Denied by the user.' })
  fake.end()
})

test('an aborted permission request resolves as a deny', async () => {
  const { fake } = harness()
  const ac = new AbortController()
  const pending = fake.canUseTool('Bash', {}, { signal: ac.signal, toolUseID: 'tu' } as never)
  ac.abort()
  assert.equal((await pending)?.behavior, 'deny')
  fake.end()
})

test('control frames call the SDK', async () => {
  const { fake, host } = harness()
  await host.handle({ type: 'interrupt' })
  await host.handle({ type: 'stop_task', taskId: 't1' })
  await host.handle({ type: 'set_model', model: 'claude-opus-5-5' })
  await host.handle({ type: 'set_model', model: null })
  await host.handle({ type: 'set_mode', mode: 'plan' })
  assert.deepEqual(fake.calls, [
    'interrupt',
    'stopTask t1',
    'setModel claude-opus-5-5',
    'setModel undefined',
    'setPermissionMode plan',
  ])
  fake.end()
})

test('AskUserQuestion answers reach updatedInput, keyed by question text', async () => {
  const { fake, host, sent } = harness()
  const input = { questions: [{ question: 'Which library?', header: 'Lib', options: [] }] }
  const pending = fake.canUseTool('AskUserQuestion', input, {
    signal: new AbortController().signal,
    toolUseID: 'q1',
  } as never)
  const req = sent.find((f) => f.type === 'permission_request') as { id: string }
  await host.handle({
    type: 'permission_decision',
    id: req.id,
    allow: true,
    answers: { 'Which library?': 'date-fns' },
  })
  assert.deepEqual(await pending, {
    behavior: 'allow',
    updatedInput: { ...input, answers: { 'Which library?': 'date-fns' } },
  })
  fake.end()
})

test('approving with a mode switches the mode before the tool runs, and reports it', async () => {
  const { fake, host, sent } = harness()
  const pending = fake.canUseTool('ExitPlanMode', { plan: '# Plan' }, {
    signal: new AbortController().signal,
    toolUseID: 'p1',
  } as never)
  const req = sent.find((f) => f.type === 'permission_request') as { id: string }
  await host.handle({ type: 'permission_decision', id: req.id, allow: true, mode: 'acceptEdits' })
  assert.deepEqual(await pending, { behavior: 'allow', updatedInput: { plan: '# Plan' } })
  assert.deepEqual(fake.calls, ['setPermissionMode acceptEdits'])
  assert.deepEqual(sent.at(-1), { type: 'state', turn: 'idle', tasks: [], mode: 'acceptEdits' })
  fake.end()
})

test('keep planning: a deny carries the feedback to the model', async () => {
  const { fake, host, sent } = harness()
  const pending = fake.canUseTool('ExitPlanMode', { plan: '# Plan' }, {
    signal: new AbortController().signal,
    toolUseID: 'p2',
  } as never)
  const req = sent.find((f) => f.type === 'permission_request') as { id: string }
  await host.handle({
    type: 'permission_decision',
    id: req.id,
    allow: false,
    message: 'Split step 2',
  })
  assert.deepEqual(await pending, { behavior: 'deny', message: 'Split step 2' })
  assert.deepEqual(fake.calls, [])
  fake.end()
})

test('remembered suggestions become session-only allow rules', async () => {
  const { fake, host, sent } = harness()
  const suggestions = [
    {
      type: 'addRules',
      rules: [{ toolName: 'Bash', ruleContent: 'npm test:*' }],
      behavior: 'allow',
      destination: 'localSettings',
    },
    { type: 'setMode', mode: 'acceptEdits', destination: 'session' },
    { type: 'addDirectories', directories: ['/'], destination: 'session' },
    { type: 'addRules', rules: [{ toolName: 'Bash' }], behavior: 'deny', destination: 'session' },
  ]
  const opts = { signal: new AbortController().signal, toolUseID: 'r1', suggestions } as never
  const first = fake.canUseTool('Bash', { command: 'npm test' }, opts)
  const req = sent.find((f) => f.type === 'permission_request') as {
    id: string
    suggestions: unknown[]
  }
  assert.deepEqual(req.suggestions, suggestions, 'the card sees every suggestion')
  await host.handle({ type: 'permission_decision', id: req.id, allow: true, remember: true })
  assert.deepEqual(await first, {
    behavior: 'allow',
    updatedInput: { command: 'npm test' },
    updatedPermissions: [
      {
        type: 'addRules',
        rules: [{ toolName: 'Bash', ruleContent: 'npm test:*' }],
        behavior: 'allow',
        destination: 'session',
      },
    ],
  })

  // Without remember, suggestions are not applied.
  const second = fake.canUseTool('Bash', { command: 'npm test' }, opts)
  const req2 = sent.filter((f) => f.type === 'permission_request').at(-1) as { id: string }
  await host.handle({ type: 'permission_decision', id: req2.id, allow: true })
  assert.equal(((await second) as { updatedPermissions?: unknown }).updatedPermissions, undefined)
  fake.end()
})

test('the mode is reported from init, status messages and set_mode, once per change', async () => {
  const { fake, host, sent, done } = harness()
  const modes = () =>
    sent.filter((f) => f.type === 'state').map((f) => (f as { mode: string }).mode)
  fake.emit(
    { type: 'system', subtype: 'init', session_id: 's', permissionMode: 'plan' },
    { type: 'system', subtype: 'status', status: null, permissionMode: 'plan' },
    { type: 'system', subtype: 'status', status: 'requesting' },
    { type: 'system', subtype: 'status', status: null, permissionMode: 'default' },
  )
  await tick()
  await host.handle({ type: 'set_mode', mode: 'acceptEdits' })
  fake.end()
  await done
  assert.deepEqual(modes(), ['plan', 'default', 'acceptEdits'])
})

/** A git for two clones: /workspace/app on renovate/x pushing to
 * origin/renovate/x, and /workspace/infra on main with no upstream. */
const fakeGit: Git = async (args, dir) => {
  const key = `${dir}: ${args.join(' ')}`
  const answers: Record<string, string> = {
    '/workspace/app: remote get-url origin': 'https://github.com/Octo/App.git',
    '/workspace/app: rev-parse --abbrev-ref @{push}': 'origin/renovate/x',
    '/workspace/app: branch --show-current': 'renovate/x',
    '/workspace/infra: remote get-url origin': 'git@github.com:octo/infra',
    '/workspace/infra: branch --show-current': 'main',
    '/workspace/agent: rev-parse --abbrev-ref @{push}': 'origin/agent/fix',
    // Branches on GitHub: renovate/x and main exist; anything else is new,
    // except in /workspace/offline, where git cannot reach the remote.
    '/workspace/app: ls-remote --heads origin refs/heads/renovate/x': 'abc\trefs/heads/renovate/x',
    '/workspace/infra: ls-remote --heads origin refs/heads/main': 'def\trefs/heads/main',
    '/workspace/offline: remote get-url origin': 'https://github.com/octo/app.git',
  }
  if (args[0] === 'ls-remote' && dir !== '/workspace/offline') return answers[key] ?? ''
  return answers[key] ?? null
}

test('owner/name from GitHub remote URLs', () => {
  assert.equal(repoFromURL('https://github.com/octo/app.git'), 'octo/app')
  assert.equal(repoFromURL('http://github.com/octo/app'), 'octo/app')
  assert.equal(repoFromURL('git@github.com:octo/my.repo.git'), 'octo/my.repo')
  assert.equal(repoFromURL('https://gitlab.com/octo/app.git'), '')
  assert.equal(repoFromURL('origin'), '')
})

test('approvals are completed from git in the directory the command runs in', async () => {
  const { approvals: got, refused } = await resolveApprovals(
    [
      { action: 'push', remote: '', target: '' },
      { action: 'push', remote: 'origin', target: 'HEAD', dir: '../infra' },
      { action: 'push', remote: '', target: '', dir: '/workspace/agent' },
      { action: 'close', target: '3' },
      { action: 'label', target: '', repo: 'Octo/Other' },
      { action: 'workflow', target: 'deploy.yml', dir: '/nowhere' },
    ],
    '/workspace/app',
    fakeGit,
  )
  assert.equal(refused, undefined)
  assert.deepEqual(got, [
    {
      action: 'push',
      repo: 'octo/app',
      target: 'refs/heads/renovate/x',
      summary: 'push to renovate/x in Octo/App',
    },
    {
      action: 'push',
      repo: 'octo/infra',
      target: 'refs/heads/main',
      summary: 'push to main in octo/infra',
    },
    { action: 'close', repo: 'octo/app', target: '3', summary: 'close #3 in Octo/App' },
    { action: 'label', repo: 'octo/other', target: '', summary: 'set labels in Octo/Other' },
    {
      action: 'workflow',
      repo: '',
      target: '',
      summary:
        'run the deploy.yml workflow (agent-hub could not tell which repo, so GitHub may refuse it)',
    },
  ])
})

test('a push that would create a branch outside agent/ is refused, not asked about', async () => {
  const created = await resolveApprovals(
    [{ action: 'push', remote: 'origin', target: 'k1-check/approval' }],
    '/workspace/app',
    fakeGit,
  )
  assert.deepEqual(created.approvals, [])
  assert.equal(created.refused?.rule, 'git-push-new-branch')
  assert.match(created.refused!.reason, /k1-check\/approval does not exist in Octo\/App/)

  // When git cannot tell, the card still asks and the proxy decides.
  const unknown = await resolveApprovals(
    [{ action: 'push', remote: 'origin', target: 'k1-check/approval' }],
    '/workspace/offline',
    fakeGit,
  )
  assert.equal(unknown.refused, undefined)
  assert.equal(unknown.approvals[0]?.target, 'refs/heads/k1-check/approval')

  // Through the hook: denied and reported like any policy refusal.
  const { fake, sent } = harness(undefined, fakeGit)
  const hook = fake.options.hooks!.PreToolUse![0]!.hooks[0]!
  const out = (await hook(
    {
      hook_event_name: 'PreToolUse',
      tool_name: 'Bash',
      tool_input: { command: 'git push origin k1-check/approval' },
      tool_use_id: 't9',
      cwd: '/workspace/app',
    } as never,
    't9',
    { signal: new AbortController().signal },
  )) as { hookSpecificOutput: { permissionDecision: string } }
  assert.equal(out.hookSpecificOutput.permissionDecision, 'deny')
  assert.deepEqual(
    sent.map((f) => [f.type, (f as { rule?: string }).rule]),
    [['policy_denied', 'git-push-new-branch']],
  )
  fake.end()
})

test('a GitHub action that needs approval is asked about first, and its card names it', async () => {
  const { fake, host, sent } = harness(undefined, fakeGit)
  const hook = fake.options.hooks!.PreToolUse![0]!.hooks[0]!
  const call = (command: string, id: string) =>
    hook(
      {
        hook_event_name: 'PreToolUse',
        tool_name: 'Bash',
        tool_input: { command },
        tool_use_id: id,
        cwd: '/workspace/app',
      } as never,
      id,
      { signal: new AbortController().signal },
    ) as Promise<{
      hookSpecificOutput?: { permissionDecision: string; permissionDecisionReason: string }
    }>

  // A push to the agent's own branch is the proxy's call: no card.
  assert.deepEqual(await call('git push origin agent/fix', 't0'), {})

  const out = await call('git push', 't1')
  assert.equal(out.hookSpecificOutput?.permissionDecision, 'ask')
  assert.match(out.hookSpecificOutput!.permissionDecisionReason, /push to renovate\/x in Octo\/App/)
  assert.equal(sent.length, 0)

  const signal = new AbortController().signal
  const suggestions = [
    { type: 'addRules', rules: [{ toolName: 'Bash' }], behavior: 'allow', destination: 'session' },
  ]
  const pending = fake.canUseTool('Bash', { command: 'git push' }, {
    signal,
    toolUseID: 't1',
    suggestions,
  } as never)
  const req = sent.find((f) => f.type === 'permission_request') as {
    id: string
    approvals?: unknown[]
    suggestions?: unknown[]
  }
  assert.deepEqual(req.approvals, [
    {
      action: 'push',
      repo: 'octo/app',
      target: 'refs/heads/renovate/x',
      summary: 'push to renovate/x in Octo/App',
    },
  ])
  // One approval covers one command: no "don't ask again".
  assert.equal(req.suggestions, undefined)
  await host.handle({ type: 'permission_decision', id: req.id, allow: true, remember: true })
  assert.deepEqual(await pending, { behavior: 'allow', updatedInput: { command: 'git push' } })

  // The approvals belong to that tool call only.
  fake.canUseTool('Bash', { command: 'git push' }, { signal, toolUseID: 't1' } as never)
  const again = sent.filter((f) => f.type === 'permission_request').at(-1) as {
    approvals?: unknown[]
  }
  assert.equal(again.approvals, undefined)
  fake.end()
})

/** A workspace whose checkouts finish when the test says. */
function fakeWorkspace() {
  const pending: { repos: string[]; done: (c: Checkout) => void }[] = []
  return {
    pending,
    checkout: (repos: string[]) => new Promise<Checkout>((done) => pending.push({ repos, done })),
  }
}

const checkedOut = (claudeMdChanged: boolean): Checkout => ({
  repos: [{ repo: 'octo/app', dir: 'app', error: '' }],
  skills: [{ name: 'app-deploy', repo: 'octo/app', description: 'Deploys' }],
  claudeMdChanged,
})

const content = (m: IteratorResult<SDKUserMessage>) =>
  (m.value as { message: { content: string } }).message.content

test('a checkout holds messages back, then restarts the query with resume to load CLAUDE.md', async () => {
  const ws = fakeWorkspace()
  let made = 0
  const { fake, host, sent, done } = harness('sess-0', undefined, {
    workspace: ws,
    mcpServers: () => ({ [`server-${++made}`]: { type: 'stdio', command: 'x' } }),
  })
  fake.emit({ type: 'system', subtype: 'init', session_id: 'sess-1', permissionMode: 'default' })
  await tick()

  // The controller sends the checkout, then the message naming the repo.
  const checkout = host.handle({ type: 'checkout', repos: ['octo/app'] })
  await host.handle({ type: 'user', messageId: 1, text: 'look at @app' })
  const firstPrompt = fake.prompt
  let pulled = false
  void firstPrompt.next().then(() => (pulled = true))
  await tick()
  assert.equal(pulled, false, 'the message waits for the checkout')
  assert.deepEqual(ws.pending[0].repos, ['octo/app'])

  ws.pending[0].done(checkedOut(true))
  await checkout
  assert.deepEqual(
    sent.find((f) => f.type === 'workspace'),
    { type: 'workspace', repos: checkedOut(true).repos, skills: checkedOut(true).skills },
  )
  assert.deepEqual(fake.calls, ['reloadSkills', 'close'])

  // The new query resumes the session it was in, with fresh MCP servers,
  // and it gets the message: the old prompt stream ends without it.
  const next = await fake.prompt.next()
  assert.equal(content(next), 'look at @app')
  assert.equal(fake.started.length, 2)
  assert.equal(fake.started[1].resume, 'sess-1')
  assert.deepEqual(Object.keys(fake.started[0].mcpServers!), ['server-1'])
  assert.deepEqual(Object.keys(fake.started[1].mcpServers!), ['server-2'])
  await tick()
  assert.equal(pulled, true)
  assert.equal(
    sent.filter((f) => f.type === 'delivered').length,
    1,
    'delivered once, to the new query',
  )
  fake.end()
  await done
})

test('a new_session frame forgets the session and starts the next query without resume', async () => {
  let cleared = 0
  const { fake, host, saved, done } = harness('sess-0', undefined, {
    clearSessionId: () => cleared++,
  })
  fake.emit({ type: 'system', subtype: 'init', session_id: 'sess-1', permissionMode: 'default' })
  await tick()
  assert.equal(fake.started[0].resume, 'sess-0')

  await host.handle({ type: 'new_session' })
  await host.handle({ type: 'user', messageId: 1, text: 'the plan' })
  assert.equal(cleared, 1)
  assert.deepEqual(fake.calls, ['close'])

  // The queued message reaches the new query, which resumes nothing.
  const next = await fake.prompt.next()
  assert.equal(content(next), 'the plan')
  assert.equal(fake.started.length, 2)
  assert.equal(fake.started[1].resume, undefined)
  assert.equal(fake.started[1].cwd, '/workspace')

  fake.emit({ type: 'system', subtype: 'init', session_id: 'sess-2', permissionMode: 'default' })
  await tick()
  assert.deepEqual(saved, ['sess-1', 'sess-2'])
  fake.end()
  await done
})

test('a restart waits for the turn and background tasks to finish', async () => {
  const ws = fakeWorkspace()
  const { fake, host, done } = harness(undefined, undefined, { workspace: ws })
  fake.emit({ type: 'system', subtype: 'session_state_changed', state: 'running' })
  fake.emit({ type: 'system', subtype: 'background_tasks_changed', tasks: [{ task_id: 't1' }] })
  await tick()

  const checkout = host.checkout(['octo/app'])
  ws.pending[0].done(checkedOut(true))
  await checkout
  assert.deepEqual(fake.calls, ['reloadSkills'], 'no restart mid-turn')

  fake.emit({ type: 'system', subtype: 'session_state_changed', state: 'idle' })
  await tick()
  assert.equal(fake.calls.includes('close'), false, 'no restart while a task runs')

  fake.emit({ type: 'system', subtype: 'background_tasks_changed', tasks: [] })
  await tick()
  await tick()
  assert.equal(fake.calls.includes('close'), true)
  assert.equal(fake.started.length, 2)
  fake.end()
  await done
})

test('no restart when CLAUDE.md did not change, and no reload without skills', async () => {
  const ws = fakeWorkspace()
  const { fake, host, done } = harness(undefined, undefined, { workspace: ws })
  const checkout = host.checkout(['octo/app'])
  ws.pending[0].done({ ...checkedOut(false), skills: [] })
  await checkout
  assert.deepEqual(fake.calls, [])
  assert.equal(fake.started.length, 1)
  fake.end()
  await done
})

test('a new session waits for its first message, then starts inside its only repo', async () => {
  const ws = fakeWorkspace()
  const dirs: string[][] = []
  const { fake, host } = harness(undefined, undefined, {
    workspace: ws,
    startIn: (repoDirs) => {
      dirs.push(repoDirs)
      return repoDirs.length === 1 ? `/workspace/${repoDirs[0]}` : '/workspace'
    },
  })
  // The mode picked before anything is sent is kept for the first query.
  await host.handle({ type: 'set_mode', mode: 'plan' })
  const checkout = host.handle({ type: 'checkout', repos: ['octo/app'] })
  await host.handle({ type: 'user', messageId: 1, text: 'look at @app' })
  await tick()
  assert.equal(fake.started.length, 0, 'no query while the checkout runs')

  ws.pending[0].done(checkedOut(true))
  await checkout
  const next = await fake.prompt.next()
  assert.equal(content(next), 'look at @app')
  assert.deepEqual(dirs, [['app']])
  assert.equal(fake.started.length, 1)
  assert.equal(fake.options.cwd, '/workspace/app')
  assert.equal(fake.options.permissionMode, 'plan')

  // It started after the checkout, so it already has the skills and the new
  // CLAUDE.md: nothing to reload, and the end of the turn restarts nothing.
  fake.emit({ type: 'result', subtype: 'success' })
  await tick()
  assert.deepEqual(fake.calls, [])
})

test('a resumed session starts at once, where it started before', async () => {
  let asked = false
  const { fake } = harness('sess-0', undefined, {
    options: { cwd: '/workspace/app' },
    startIn: () => {
      asked = true
      return '/workspace'
    },
  })
  await tick()
  assert.equal(fake.started.length, 1)
  assert.equal(fake.options.cwd, '/workspace/app')
  assert.equal(asked, false)
})
