import { test } from 'node:test'
import assert from 'node:assert/strict'
import { z } from 'zod'
import {
  type Repos,
  agentHubServer,
  agentHubTools,
  checkoutRepo,
  controllerRepos,
  requestUserAction,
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
  const server = agentHubServer(() => {}, repos)
  assert.equal(server.type, 'sdk')
  assert.equal(server.name, 'agent-hub')
  assert.deepEqual(agentHubTools, [
    'mcp__agent-hub__request_user_action',
    'mcp__agent-hub__checkout_repo',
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
