// Named UI states for the preview and its screenshots, each a thread's event
// log as the controller would replay it. The data is made up: this repo is
// public, so no real thread is copied here.
import type { DeletedThread, Mode, OpenPR, PlanWindow, ThreadRepo } from '@/lib/api'

export interface PreviewState {
  name: string
  description: string
  title: string
  model?: string
  mode?: Mode
  events: { kind: string; payload: unknown }[]
  /** Text deltas still streaming after the events. */
  streaming?: string[]
  repos?: ThreadRepo[]
  /** Open pull requests for the sidebar's To review section. */
  prs?: OpenPR[]
  /** Plan usage windows, as the credential proxy reports them. */
  plan?: PlanWindow[]
  /** Deleted threads, for the sidebar's Recently deleted section. */
  deleted?: DeletedThread[]
}

type Ev = PreviewState['events'][number]

const user = (id: number, text: string): Ev[] => [
  { kind: 'user_message', payload: { id, text, createdBy: 'you@example.com', state: 'delivered' } },
]
const turn = (id: number): Ev => ({ kind: 'turn_started', payload: { id, startedBy: 'user' } })
const ended = (id: number): Ev => ({ kind: 'turn_ended', payload: { id, status: 'completed' } })
const running = (mode = 'acceptEdits'): Ev => ({
  kind: 'agent_state',
  payload: { turn: 'running', mode, tasks: [] },
})
const idle = (mode = 'acceptEdits'): Ev => ({
  kind: 'agent_state',
  payload: { turn: 'idle', mode, tasks: [] },
})
const say = (text: string): Ev => ({
  kind: 'sdk',
  payload: { type: 'assistant', message: { content: [{ type: 'text', text }] } },
})
const tool = (id: string, name: string, input: Record<string, unknown>): Ev => ({
  kind: 'sdk',
  payload: { type: 'assistant', message: { content: [{ type: 'tool_use', id, name, input }] } },
})
const result = (id: string, content: string, isError = false): Ev => ({
  kind: 'sdk',
  payload: {
    type: 'user',
    message: { content: [{ type: 'tool_result', tool_use_id: id, content, is_error: isError }] },
  },
})
const ask = (id: string, toolName: string, input: Record<string, unknown>, extra = {}): Ev => ({
  kind: 'permission_request',
  payload: { id, toolName, input, ...extra },
})
const usage: Ev = {
  kind: 'sdk',
  payload: {
    type: 'rate_limit_event',
    rate_limit_info: { rateLimitType: 'five_hour', status: 'allowed', utilization: 0.34 },
  },
}

const REPOS: ThreadRepo[] = [
  {
    repo: 'example/app',
    url: 'https://github.com/example/app',
    branches: [
      {
        name: 'agent/t1-retry',
        pr: {
          number: 42,
          state: 'open',
          draft: true,
          url: 'https://github.com/example/app/pull/42',
        },
      },
    ],
  },
]

const workspace: Ev = {
  kind: 'workspace',
  payload: {
    repos: [{ repo: 'example/app', dir: 'app', error: '' }],
    skills: [{ name: 'deploy', repo: 'example/app', description: 'Deploy the app' }],
  },
}

/** A finished exchange: a request, some tool work, and an answer. */
const conversation: Ev[] = [
  { kind: 'session', payload: { state: 'starting' } },
  workspace,
  ...user(
    1,
    '@example/app the HTTP client gives up after the first failure. Add retries with backoff.',
  ),
  turn(1),
  running(),
  usage,
  say("I'll look at how the client sends requests first."),
  tool('t1', 'Grep', { pattern: 'client.Do', path: 'app' }),
  result('t1', 'app/internal/client/retry.go:14:\t\tresp, err := client.Do(req)'),
  tool('t2', 'Read', { file_path: '/workspace/app/internal/client/retry.go' }),
  result('t2', 'package client\n\nfunc Do(ctx context.Context, req *http.Request) ...'),
  tool('t3', 'Edit', {
    file_path: '/workspace/app/internal/client/retry.go',
    old_string: 'for i := 0; i < 3; i++ {',
    new_string:
      'for i := 0; i < maxAttempts; i++ {\n\t\tif i > 0 {\n\t\t\ttime.Sleep(backoff(i))\n\t\t}',
  }),
  result('t3', 'The file was updated.'),
  tool('t4', 'Bash', { command: 'cd /workspace/app && go test ./internal/client/...' }),
  result('t4', 'ok  \texample/app/internal/client\t0.412s'),
  say(
    [
      'Retries now back off exponentially, up to `maxAttempts` (default 4):',
      '',
      '| Attempt | Wait |',
      '|---|---|',
      '| 2 | 200 ms |',
      '| 3 | 400 ms |',
      '| 4 | 800 ms |',
      '',
      'The tests pass. I opened **draft PR #42** with the change.',
    ].join('\n'),
  ),
  ended(1),
  idle(),
]

// A planning session that has used most of its context window.
const fullContext: Ev[] = [
  {
    kind: 'sdk',
    payload: {
      type: 'assistant',
      message: {
        content: [],
        usage: {
          input_tokens: 9,
          cache_read_input_tokens: 131_500,
          cache_creation_input_tokens: 2_100,
        },
      },
    },
  },
  {
    kind: 'sdk',
    payload: {
      type: 'result',
      subtype: 'success',
      total_cost_usd: 3.42,
      usage: { cache_read_input_tokens: 2_310_400, cache_creation_input_tokens: 141_900 },
      modelUsage: { 'claude-opus-5-5': { contextWindow: 200_000 } },
    },
  },
]

const plan = [
  '# Plan: retries with backoff',
  '',
  '## Context',
  'The HTTP client gives up after the first failure, so a single dropped connection fails a whole sync.',
  '',
  '## Steps',
  ...Array.from(
    { length: 12 },
    (_, i) =>
      `${i + 1}. Step ${i + 1}: change the part of the client that handles case ${i + 1}, with a test.`,
  ),
  '',
  '## Verification',
  '- `go test ./...`',
  '- A local run against a flaky test server.',
].join('\n')

const secretCard = (status: string, keys: unknown[]): Ev => ({
  kind: 'secret_request',
  payload: {
    id: 1,
    requestId: 's1',
    repo: 'example/infra',
    branch: 'agent/t1-demo-secrets',
    path: 'apps/demo/externalsecret.yaml',
    namespace: 'demo',
    names: ['demo-app'],
    keys,
    status,
  },
})
const apiToken = {
  name: 'demo.demo-app.API_TOKEN',
  store: 'bitwarden',
  class: 'own',
  description: 'The API token from the vendor dashboard, under Settings > API',
  kind: 'entered',
}
const sessionKey = {
  name: 'demo.demo-app.SESSION_KEY',
  store: 'bitwarden',
  class: 'own',
  description: 'Signs session cookies; any long random string',
  kind: 'random',
}

/** A 320x180 made-up UI mock, as attach_screenshot would send it. */
const placeholderPng =
  'iVBORw0KGgoAAAANSUhEUgAAAUAAAAC0CAIAAABqhmJGAAACBElEQVR42u3TsQ2AMAxFwYxhKaOwHbtGKdJTZ4B0BAkZTroJ7P9KRAWSKk4AAgYEDAgYBAwIGBAwIGAQMCBgQMAgYEDAgIABAYOAAQEDAgYEDAIGkgd8nBespCVgBIyAEbCABYyABYyAETACRsAIWMDGioAFjIARMAIWsIARsIARMAJGwAgYAQtYwAhYwAgYASNgAQsYAQsYBCxgBIyAEbCABYyABYyAETACRsAIWMACRsACRsAIGAELWMAI+H8BAwIGBAwCBgQMCBgQMAgYEDAgYEDAIGBAwICAQcCAgAEBAwIGAQMCBgQMAr6t9QHsEDAIWMAgYEDAIGABg4AFDAIGBAwCFjAIWMAgYBCwgEHAAgYBAwIGAQsYBCxgEDAgYBCwgEHAgIBBwAIGAQsYBAwIGAQsYBCwgEHAgIBBwAIGAQMCBgELGAQsYBAwIGAQsIBBwAIGAYOABQwCFjAIGBAwCFjAIGABg4ABAYOABQwC9gAQMAhYwCBgAYOAAQGDgAUMAhYwCBgQMAhYwCBgQMAgYAGDgAUMAgYEDAIWMAhYwCBgQMAgYAGDgAEBg4AFDAIWMAgYEDAIWMAgYAGDgEHAAgYBCxgEDAgYBCxgELCAQcCAgEHATwQMvEjAIGBAwICAQcCAgAEBAwIGAQMCBgQMAgYEDAgYEDAIGBAwIGBAwPARE3AWa7Q/gvemAAAAAElFTkSuQmCC'

export const states: PreviewState[] = [
  {
    name: 'empty',
    description: 'A new thread with no messages',
    title: 'New thread',
    events: [],
  },
  {
    name: 'conversation',
    description: 'A finished exchange with tool calls, a table and a PR chip',
    title: 'HTTP client retries',
    model: 'claude-opus-5-5',
    events: conversation,
    repos: REPOS,
    prs: [
      {
        number: 42,
        title: 'Retry transient HTTP failures with backoff',
        state: 'open',
        draft: false,
        url: 'https://github.com/example/app/pull/42',
        repo: 'example/app',
        branch: 'agent/feat/retries',
        threadId: 1,
        threadTitle: 'HTTP client retries',
      },
      {
        number: 17,
        title: 'Bump the chart to 2.4.0',
        state: 'open',
        draft: false,
        url: 'https://github.com/example/infra/pull/17',
        repo: 'example/infra',
        branch: 'agent/chore/chart',
        threadId: 2,
        threadTitle: 'Bump the chart version',
      },
    ],
  },
  {
    name: 'working',
    description: 'A turn in progress: a tool running and text streaming',
    title: 'HTTP client retries',
    events: [
      ...conversation.slice(0, 11),
      tool('t3', 'Bash', { command: 'cd /workspace/app && go test -race ./...' }),
    ],
    streaming: ['Running the full test suite with the race detector'],
    repos: REPOS,
  },
  {
    name: 'questions',
    description: 'AskUserQuestion with three questions',
    title: 'HTTP client retries',
    events: [
      ...conversation.slice(0, 7),
      ask('q1', 'AskUserQuestion', {
        questions: [
          {
            header: 'Attempts',
            question: 'How many attempts should a request get before it fails?',
            options: [
              {
                label: '4 (Recommended)',
                description: 'About 1.4 s of waiting in the worst case.',
              },
              { label: '3', description: 'Fails faster, but rides out fewer blips.' },
              { label: '6', description: 'Rides out longer outages; about 6 s worst case.' },
            ],
          },
          {
            header: 'Methods',
            question: 'Which requests may be retried?',
            multiSelect: true,
            options: [
              { label: 'GET and HEAD', description: 'Always safe to repeat.' },
              { label: 'PUT and DELETE', description: 'Idempotent by contract.' },
              { label: 'POST with an idempotency key' },
            ],
          },
          {
            header: 'Jitter',
            question: 'Should the backoff add random jitter?',
            options: [
              {
                label: 'Yes, full jitter (Recommended)',
                description: 'Spreads out retries from many clients.',
              },
              { label: 'No', description: 'Predictable waits, easier to test.' },
            ],
          },
        ],
      }),
    ],
  },
  {
    name: 'plan',
    description: 'A long plan waiting for approval in plan mode',
    title: 'HTTP client retries',
    mode: 'plan',
    events: [
      ...conversation.slice(0, 7).map((e) => (e.kind === 'agent_state' ? running('plan') : e)),
      ask('p1', 'ExitPlanMode', { plan }),
    ],
  },
  {
    name: 'plan-fresh',
    description:
      'A plan waiting for approval with the context past half full: the fresh-session box is ticked',
    title: 'HTTP client retries',
    mode: 'plan',
    events: [
      ...conversation.slice(0, 7).map((e) => (e.kind === 'agent_state' ? running('plan') : e)),
      ...fullContext,
      ask('p1', 'ExitPlanMode', { plan }),
    ],
  },
  {
    name: 'new-session',
    description:
      'A plan approved in a fresh session: the divider, then the plan as its first message',
    title: 'HTTP client retries',
    events: [
      ...conversation.slice(0, 7).map((e) => (e.kind === 'agent_state' ? running('plan') : e)),
      ...fullContext,
      ask('p1', 'ExitPlanMode', { plan }),
      {
        kind: 'permission_decision',
        payload: {
          id: 'p1',
          allow: false,
          message: 'Approved; the work continues in a fresh session.',
          by: 'you@example.com',
        },
      },
      ended(1),
      { kind: 'session', payload: { state: 'new', by: 'you@example.com' } },
      ...user(
        2,
        // Shortened so the divider stays in view; the real message is the whole plan.
        '# Plan: retries with backoff\n\n1. Add a backoff helper.\n2. Retry idempotent requests.\n\n---\nThis plan was approved in a new session. Implement it, and keep docs/plans/http-retries/progress.md up to date as you go.',
      ),
      turn(2),
      running(),
      {
        kind: 'sdk',
        payload: {
          type: 'assistant',
          message: {
            content: [
              { type: 'text', text: 'Starting with the backoff helper in `client/retry.go`.' },
            ],
            usage: {
              input_tokens: 6,
              cache_read_input_tokens: 0,
              cache_creation_input_tokens: 21_400,
            },
          },
        },
      },
    ],
  },
  {
    name: 'screenshot',
    description: 'The agent attached a screenshot of its UI change with attach_screenshot',
    title: 'HTTP client retries',
    events: [
      ...conversation.slice(0, 7),
      tool('s1', 'mcp__agent-hub__attach_screenshot', {
        path: 'app/web/screenshots/retry-banner-desktop.png',
      }),
      {
        kind: 'sdk',
        payload: {
          type: 'user',
          message: {
            content: [
              {
                type: 'tool_result',
                tool_use_id: 's1',
                content: [
                  {
                    type: 'image',
                    source: { type: 'base64', media_type: 'image/png', data: placeholderPng },
                  },
                  {
                    type: 'text',
                    text: 'app/web/screenshots/retry-banner-desktop.png is shown in chat.',
                  },
                ],
              },
            ],
          },
        },
      },
      say('The retry banner now shows the next attempt time.'),
      ended(1),
      idle(),
    ],
  },
  {
    name: 'usage-limit',
    description: 'A turn stopped on a usage limit, with the automatic resume pending',
    title: 'HTTP client retries',
    events: [
      ...conversation.slice(0, 11),
      {
        kind: 'turn_ended',
        payload: { id: 1, status: 'failed', failureReason: 'rate_limit_error' },
      },
      {
        kind: 'resume_scheduled',
        payload: { at: new Date(Date.now() + 47 * 60_000).toISOString(), attempt: 1, known: true },
      },
    ],
  },
  {
    name: 'permission',
    description: 'A Bash command waiting for permission',
    title: 'HTTP client retries',
    mode: 'default',
    events: [
      ...conversation.slice(0, 7).map((e) => (e.kind === 'agent_state' ? running('default') : e)),
      ask(
        'b1',
        'Bash',
        { command: 'cd /workspace/app && go test ./...', description: 'Run the test suite' },
        {
          suggestions: [
            {
              type: 'addRules',
              behavior: 'allow',
              rules: [{ toolName: 'Bash', ruleContent: 'go test:*' }],
              destination: 'session',
            },
          ],
        },
      ),
    ],
  },
  {
    name: 'handoff',
    description: 'A handoff card asking you to run commands',
    title: 'HTTP client retries',
    events: [
      ...conversation.slice(0, 7),
      {
        kind: 'user_action',
        payload: {
          id: 'h1',
          title: 'Check the staging pods',
          why: "I can't reach the cluster from this session.",
          branch: 'agent/t1-retry',
          commands: ['kubectl -n app get pods', 'kubectl -n app logs deploy/app --tail=50'],
          expected: 'Every pod Running, and no retry errors in the log.',
        },
      },
    ],
  },
  {
    name: 'merge',
    description: 'A merge card waiting for you to merge a pull request',
    title: 'HTTP client retries',
    events: [
      ...conversation.slice(0, 7),
      {
        kind: 'user_action',
        payload: {
          id: 'm1',
          title: 'Merge the pull request from agent/t1-retry',
          why: 'https://github.com/octo/app/pull/12',
          branch: 'agent/t1-retry',
          commands: [],
          expected: 'The pull request is merged on GitHub.',
          kind: 'merge',
          repo: 'octo/app',
        },
      },
    ],
  },
  {
    name: 'secret-approval',
    description: 'A secret card asking you to approve keys before the values are created',
    title: 'Demo app secrets',
    events: [
      ...conversation.slice(0, 7),
      secretCard('needs_approval', [
        {
          name: 'demo.demo-app.DB_PASSWORD',
          store: 'bitwarden-cloudflare',
          class: 'approval',
          reasons: [
            'read from the Cloudflare project (written by cloudflare-infra)',
            'already used in "apps/demo/deployment.yaml" on main',
          ],
          description: 'The database password the app connects with',
          kind: 'random',
        },
        apiToken,
      ]),
    ],
  },
  {
    name: 'secret',
    description: 'A secret card asking you to create values in Bitwarden',
    title: 'Demo app secrets',
    events: [
      ...conversation.slice(0, 7),
      secretCard('needs_approval', [apiToken, sessionKey]),
      {
        kind: 'secret_decision',
        payload: { id: 's1', response: 'approve', status: 'pending', by: 'you@example.com' },
      },
    ],
  },
  {
    name: 'decided',
    description:
      'Answered questions, questions taken to the chat, an approved plan and an allowed command, folded to one line each',
    title: 'HTTP client retries',
    events: [
      ...conversation.slice(0, 7),
      ask('q1', 'AskUserQuestion', {
        questions: [{ question: 'How many attempts?', options: [{ label: '4' }, { label: '3' }] }],
      }),
      {
        kind: 'permission_decision',
        payload: {
          id: 'q1',
          allow: true,
          by: 'you@example.com',
          answers: { 'How many attempts?': '4' },
        },
      },
      ask('q2', 'AskUserQuestion', {
        questions: [
          { question: 'Back off how?', options: [{ label: 'Exponential' }, { label: 'Fixed' }] },
          { question: 'Retry on 429?', options: [{ label: 'Yes' }, { label: 'No' }] },
        ],
      }),
      {
        kind: 'permission_decision',
        payload: {
          id: 'q2',
          allow: false,
          by: 'you@example.com',
          message: 'The user wants to talk about these questions in the chat before answering.',
          answers: { 'Back off how?': 'Exponential' },
        },
      },
      ask('p1', 'ExitPlanMode', { plan }),
      {
        kind: 'permission_decision',
        payload: { id: 'p1', allow: true, by: 'you@example.com', mode: 'acceptEdits' },
      },
      ask('b1', 'Bash', { command: 'cd /workspace/app && go test ./...' }),
      { kind: 'permission_decision', payload: { id: 'b1', allow: true, by: 'you@example.com' } },
      say('Approved. Starting on step 1.'),
    ],
  },
  {
    name: 'titled',
    description: 'A new thread named from its first message (the header and sidebar follow)',
    title: 'New thread',
    events: [
      ...user(1, '@example/app the login test is flaky on CI. Can you find out why?'),
      { kind: 'thread_title', payload: { title: 'The login test is flaky on CI' } },
      turn(1),
      running(),
    ],
  },
  {
    name: 'files',
    description: 'The files panel open on the Changes tab (opened by the screenshot script)',
    title: 'HTTP client retries',
    events: conversation,
    repos: REPOS,
  },
  {
    name: 'recently-deleted',
    description: 'Deleted threads in the sidebar, unfolded (opened by the screenshot script)',
    title: 'HTTP client retries',
    events: conversation,
    repos: REPOS,
    deleted: [
      {
        id: 11,
        title: 'Phase 2 eviction test',
        mode: 'acceptEdits',
        createdBy: 'you@example.com',
        createdAt: '2026-12-07T10:00:00Z',
        updatedAt: '2026-12-07T10:05:00Z',
        deletedAt: '2026-12-11T09:00:00Z',
        purgeAt: '2026-12-18T09:00:00Z',
      },
      {
        id: 12,
        title: 'What is the most common type of banana?',
        mode: 'acceptEdits',
        createdBy: 'you@example.com',
        createdAt: '2026-12-08T15:00:00Z',
        updatedAt: '2026-12-08T15:24:00Z',
        deletedAt: '2026-12-11T09:01:00Z',
        purgeAt: '2026-12-18T09:01:00Z',
      },
    ],
  },
  {
    name: 'usage-meter',
    description: 'The context and usage popover open (opened by the screenshot script)',
    title: 'HTTP client retries',
    events: [
      ...conversation,
      {
        kind: 'sdk',
        payload: {
          type: 'assistant',
          message: {
            content: [{ type: 'text', text: 'All tests pass now.' }],
            usage: {
              input_tokens: 12,
              cache_read_input_tokens: 84_210,
              cache_creation_input_tokens: 3_400,
            },
          },
        },
      },
      {
        kind: 'sdk',
        payload: {
          type: 'result',
          subtype: 'success',
          total_cost_usd: 1.87,
          usage: { cache_read_input_tokens: 1_204_331, cache_creation_input_tokens: 96_120 },
          modelUsage: { 'claude-opus-5-5': { contextWindow: 200_000 } },
        },
      },
    ],
    repos: REPOS,
    plan: [
      { type: 'five_hour', status: 'allowed', utilization: 0.34, resetsAt: 1_765_400_000_000 },
      { type: 'seven_day', status: 'allowed', utilization: 0.61, resetsAt: 1_765_900_000_000 },
    ],
  },
  {
    name: 'long-composer',
    description: 'A long message being typed (typed by the screenshot script)',
    title: 'New thread',
    events: [],
  },
]
