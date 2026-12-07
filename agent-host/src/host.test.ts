import { test } from 'node:test'
import assert from 'node:assert/strict'
import type {
  CanUseTool,
  Options,
  SDKMessage,
  SDKUserMessage,
  query,
} from '@anthropic-ai/claude-agent-sdk'
import { Host } from './host.ts'
import type { Outgoing } from './relay.ts'

/** A stand-in for the SDK: the test pushes messages out and pulls prompts in. */
class FakeQuery {
  calls: string[] = []
  options!: Options
  prompt!: AsyncIterator<SDKUserMessage>
  #out: (SDKMessage | null)[] = []
  #wake: (() => void) | null = null

  query = ((params: { prompt: AsyncIterable<SDKUserMessage>; options: Options }) => {
    this.options = params.options
    this.prompt = params.prompt[Symbol.asyncIterator]()
    return {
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

function harness(resume?: string) {
  const fake = new FakeQuery()
  const sent: Outgoing[] = []
  const saved: string[] = []
  const host = new Host({
    query: fake.query,
    options: { cwd: '/workspace' },
    resume,
    send: (f) => sent.push(f),
    saveSessionId: (id) => saved.push(id),
    log: () => {},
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
  fake.end()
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
