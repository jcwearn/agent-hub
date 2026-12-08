import { test } from 'node:test'
import assert from 'node:assert/strict'
import { z } from 'zod'
import { agentHubServer, agentHubTools, requestUserAction } from './mcp.ts'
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
  const server = agentHubServer(() => {})
  assert.equal(server.type, 'sdk')
  assert.equal(server.name, 'agent-hub')
  assert.deepEqual(agentHubTools, ['mcp__agent-hub__request_user_action'])
})
