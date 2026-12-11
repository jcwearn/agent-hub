import { test } from 'node:test'
import assert from 'node:assert/strict'
import { z } from 'zod'
import {
  type Repos,
  agentHubServer,
  agentHubTools,
  checkoutRepo,
  controllerRepos,
  controllerSecrets,
  requestSecret,
  requestUserAction,
  awaitMerge,
  type SecretRequest,
} from './mcp.ts'
import type { Outgoing } from './relay.ts'

test('request_user_action raises a card and returns at once', async () => {
  const sent: Outgoing[] = []
  const t = requestUserAction((f) => sent.push(f))
  assert.equal(t.name, 'request_user_action')
  const result = await t.handler(
    {
      title: 'Apply the CRD',
      why: 'no cluster access',
      branch: undefined,
      commands: ['kubectl apply -f crd.yaml'],
      expected_outcome: 'created',
    },
    {},
  )
  assert.equal(sent.length, 1)
  const card = sent[0] as { type: string; id: string; branch: string; expected: string }
  assert.equal(card.type, 'user_action')
  assert.equal(card.branch, '')
  assert.equal(card.expected, 'created')
  assert.match(card.id, /^[0-9a-f-]{36}$/)
  const text = (result.content[0] as { text: string }).text
  assert.ok(text.includes(card.id) && text.includes('do not wait'))
})

test('await_merge raises a merge card naming the repo and branch', async () => {
  const sent: Outgoing[] = []
  const t = awaitMerge((f) => sent.push(f))
  assert.equal(t.name, 'await_merge')
  const result = await t.handler(
    { repo: 'octo/app', branch: 'agent/fix', pr_url: 'https://github.com/octo/app/pull/3' },
    {},
  )
  assert.equal(sent.length, 1)
  const card = sent[0] as { type: string; id: string; kind: string; repo: string; branch: string }
  assert.equal(card.type, 'user_action')
  assert.equal(card.kind, 'merge')
  assert.equal(card.repo, 'octo/app')
  assert.equal(card.branch, 'agent/fix')
  const text = (result.content[0] as { text: string }).text
  assert.ok(text.includes(card.id) && text.includes('Merge card'))
})

test('await_merge needs a repo and a branch', () => {
  const schema = z.object(awaitMerge(() => {}).inputSchema)
  assert.ok(schema.safeParse({ repo: 'o/r', branch: 'b' }).success)
  assert.ok(!schema.safeParse({ repo: 'o/r', branch: '' }).success)
  assert.ok(!schema.safeParse({ branch: 'b' }).success)
})

test('the schema bounds a card', () => {
  const schema = z.object(requestUserAction(() => {}).inputSchema)
  const ok = { title: 't', why: 'w', commands: [], expected_outcome: 'e' }
  assert.ok(schema.safeParse(ok).success)
  assert.ok(!schema.safeParse({ ...ok, title: '' }).success)
  assert.ok(!schema.safeParse({ ...ok, commands: Array(31).fill('x') }).success)
  assert.ok(!schema.safeParse({ ...ok, commands: [''] }).success)
})

test('the server is named as the allowed tool names expect', () => {
  const repos: Repos = { add: async () => ({ error: '' }), checkout: async () => null }
  const server = agentHubServer(
    () => {},
    repos,
    async () => ({ error: '' }),
    '/workspace',
  )
  assert.equal(server.type, 'sdk')
  assert.equal(server.name, 'agent-hub')
  assert.deepEqual(agentHubTools, [
    'mcp__agent-hub__request_user_action',
    'mcp__agent-hub__checkout_repo',
    'mcp__agent-hub__request_secret',
    'mcp__agent-hub__await_merge',
    'mcp__agent-hub__attach_screenshot',
  ])
})

const text = (r: { content: unknown[] }) => (r.content[0] as { text: string }).text

test('checkout_repo checks the repo with the controller, then checks it out', async () => {
  const checkedOut: string[][] = []
  const repos: Repos = {
    add: async (name) =>
      name === 'app' ? { repo: 'octo/app' } : { error: `${name} is not a repo` },
    checkout: async (r) => {
      checkedOut.push(r)
      return {
        repos: [{ repo: 'octo/app', dir: 'app', error: '' }],
        skills: [{ name: 'app-deploy', repo: 'octo/app', description: '' }],
        claudeMdChanged: true,
      }
    },
  }
  const t = checkoutRepo(repos)
  const ok = await t.handler({ name: 'app' }, {})
  assert.ok(!ok.isError)
  assert.match(text(ok), /\/workspace\/app\. Its skills: app-deploy\./)
  assert.deepEqual(checkedOut, [['octo/app']])

  const refused = await t.handler({ name: 'other' }, {})
  assert.equal(refused.isError, true)
  assert.equal(text(refused), 'other is not a repo')
  assert.equal(checkedOut.length, 1, 'nothing is cloned that the controller refused')

  const failed = await checkoutRepo({
    add: async () => ({ repo: 'octo/app' }),
    checkout: async () => ({
      repos: [{ repo: 'octo/app', dir: '', error: 'git clone failed: nope' }],
      skills: [],
      claudeMdChanged: false,
    }),
  }).handler({ name: 'app' }, {})
  assert.equal(failed.isError, true)
  assert.equal(text(failed), 'git clone failed: nope')
})

test("controllerRepos posts to the session port's /session/repos with the token", async () => {
  const seen: { url: string; auth: string; body: string }[] = []
  const fakeFetch = (async (url: URL, init: RequestInit) => {
    seen.push({
      url: String(url),
      auth: (init.headers as Record<string, string>).Authorization,
      body: String(init.body),
    })
    const body = JSON.parse(String(init.body)) as { name: string }
    return body.name === 'app'
      ? Response.json({ repo: 'octo/app', defaultBranch: 'main' })
      : Response.json({ error: 'not one' }, { status: 404 })
  }) as typeof fetch
  const add = controllerRepos('ws://controller.agent-hub:8081/session/ws', 'tok', fakeFetch)
  assert.deepEqual(await add('app'), { repo: 'octo/app' })
  assert.deepEqual(await add('x'), { error: 'not one' })
  assert.equal(seen[0].url, 'http://controller.agent-hub:8081/session/repos')
  assert.equal(seen[0].auth, 'Bearer tok')
  assert.equal(seen[0].body, '{"name":"app"}')
  const secure = controllerRepos('wss://c/session/ws', 't', fakeFetch)
  await secure('app')
  assert.equal(seen[2].url, 'https://c/session/repos')
})

test('checkout_repo is marked read-only and steers away from gh api', () => {
  const t = checkoutRepo({ add: async () => ({ error: 'unused' }), checkout: async () => null })
  assert.equal(t.annotations?.readOnlyHint, true)
  assert.match(t.description, /call this first/)
  assert.match(t.description, /gh api/)
  assert.match(t.description, /plan mode/)
})

const secretArgs = {
  repo: 'octo/cluster',
  branch: 'agent/demo',
  externalsecret_path: 'apps/demo/externalsecret.yaml',
  keys: [
    { bitwarden_name: 'demo.demo-app.TOKEN', description: 'API token', kind: 'random' as const },
    { bitwarden_name: 'shared.backup.KEY', description: 'Backup key', kind: 'entered' as const },
  ],
}

test('request_secret sends names and descriptions, and returns the card', async () => {
  const sent: SecretRequest[] = []
  const t = requestSecret(async (req) => {
    sent.push(req)
    return {
      id: 'CARD1',
      approval: true,
      keys: [
        { name: 'demo.demo-app.TOKEN', class: 'own' },
        { name: 'shared.backup.KEY', class: 'approval', reasons: ['shared credential'] },
      ],
    }
  })
  assert.equal(t.name, 'request_secret')
  const result = await t.handler(secretArgs, {})
  assert.deepEqual(sent, [
    {
      repo: 'octo/cluster',
      branch: 'agent/demo',
      path: 'apps/demo/externalsecret.yaml',
      keys: [
        { name: 'demo.demo-app.TOKEN', description: 'API token', kind: 'random' },
        { name: 'shared.backup.KEY', description: 'Backup key', kind: 'entered' },
      ],
    },
  ])
  assert.ok(!result.isError)
  assert.match(text(result), /Secret card CARD1 is in front of the user/)
  assert.match(text(result), /approval first for: shared\.backup\.KEY \(shared credential\)/)
  assert.doesNotMatch(text(result), /demo\.demo-app\.TOKEN \(/)
  assert.match(text(result), /draft/)
})

test('request_secret returns a refusal as an error', async () => {
  const t = requestSecret(async () => ({ error: 'spec.dataFrom is not accepted' }))
  const result = await t.handler(secretArgs, {})
  assert.equal(result.isError, true)
  assert.equal(text(result), 'spec.dataFrom is not accepted')
})

test('request_secret has no value field and bounds its input', () => {
  const t = requestSecret(async () => ({ error: '' }))
  const schema = z.object(t.inputSchema)
  assert.ok(schema.safeParse(secretArgs).success)
  const key = secretArgs.keys[0]
  assert.ok(!schema.safeParse({ ...secretArgs, keys: [] }).success)
  assert.ok(!schema.safeParse({ ...secretArgs, keys: Array(51).fill(key) }).success)
  assert.ok(!schema.safeParse({ ...secretArgs, keys: [{ ...key, kind: 'generated' }] }).success)
  assert.ok(!schema.safeParse({ ...secretArgs, keys: [{ ...key, description: '' }] }).success)
  assert.ok(
    !schema.safeParse({ ...secretArgs, keys: [{ ...key, description: 'x'.repeat(301) }] }).success,
  )
  // A value is not part of the schema: zod drops it, and the controller
  // would refuse it anyway.
  const parsed = schema.parse({ ...secretArgs, keys: [{ ...key, value: 'hunter2' }] })
  assert.ok(!('value' in parsed.keys[0]))
  assert.match(t.description, /never ask for one/)
  assert.match(t.description, /request_user_action/)
  assert.equal(t.annotations?.readOnlyHint, undefined)
})

test("controllerSecrets posts to the session port's /session/secrets with the token", async () => {
  const seen: { url: string; auth: string; body: string }[] = []
  let reply: () => Response = () => Response.json({ id: 'C1', approval: false, keys: [] })
  const fakeFetch = (async (url: URL, init: RequestInit) => {
    seen.push({
      url: String(url),
      auth: (init.headers as Record<string, string>).Authorization,
      body: String(init.body),
    })
    return reply()
  }) as typeof fetch
  const raise = controllerSecrets('ws://controller.agent-hub:8081/session/ws', 'tok', fakeFetch)
  const req: SecretRequest = {
    repo: 'octo/cluster',
    branch: 'agent/demo',
    path: 'apps/demo/es.yaml',
    keys: [{ name: 'demo.demo-app.TOKEN', description: 'd', kind: 'random' }],
  }
  assert.deepEqual(await raise(req), { id: 'C1', approval: false, keys: [] })
  assert.equal(seen[0].url, 'http://controller.agent-hub:8081/session/secrets')
  assert.equal(seen[0].auth, 'Bearer tok')
  assert.deepEqual(JSON.parse(seen[0].body), req)

  reply = () => Response.json({ error: 'not your branch' }, { status: 422 })
  assert.deepEqual(await raise(req), { error: 'not your branch' })
  reply = () => new Response('404 page not found', { status: 404 })
  assert.match(((await raise(req)) as { error: string }).error, /no GitHub App/)
  reply = () => {
    throw new Error('refused')
  }
  assert.match(((await raise(req)) as { error: string }).error, /could not reach agent-hub/)
})
