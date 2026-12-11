import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { parseDown, type UpFrame } from './protocol.ts'

const fixture = (name: string): Record<string, unknown>[] =>
  JSON.parse(readFileSync(new URL(`../../testdata/protocol/${name}`, import.meta.url), 'utf8'))

test('every valid down fixture parses', () => {
  for (const f of fixture('down.json')) assert.deepEqual(parseDown(JSON.stringify(f)), f)
})

test('every invalid down fixture is refused', () => {
  for (const f of fixture('down-invalid.json'))
    assert.throws(() => parseDown(JSON.stringify(f)), Error, JSON.stringify(f))
  assert.throws(() => parseDown('not json'))
})

// One exemplar per up frame type, checked by the compiler against UpFrame. The
// fixtures must have exactly the same keys, so a field added to a type and not
// to the fixtures (which the Go side reads) fails here. Optional fields appear
// in both.
const exemplars: Record<UpFrame['type'], UpFrame> = {
  hello: { type: 'hello', resumeId: null, sdkVersion: '' },
  sdk: { type: 'sdk', seq: 0, message: { type: 'system' } as never },
  delta: { type: 'delta', message: { type: 'stream_event' } as never },
  state: { type: 'state', seq: 0, turn: 'idle', tasks: [], mode: '' },
  delivered: { type: 'delivered', seq: 0, messageId: 0 },
  permission_request: {
    type: 'permission_request',
    seq: 0,
    id: '',
    toolName: '',
    input: {},
    title: '',
    reason: '',
    suggestions: [],
    approvals: [],
  },
  policy_denied: { type: 'policy_denied', seq: 0, toolName: '', input: {}, rule: '', reason: '' },
  user_action: {
    type: 'user_action',
    seq: 0,
    id: '',
    title: '',
    why: '',
    branch: '',
    commands: [],
    expected: '',
    kind: 'action',
    repo: '',
  },
  workspace: { type: 'workspace', seq: 0, repos: [], skills: [] },
  error: { type: 'error', seq: 0, message: '' },
  files_result: { type: 'files_result', id: '', result: null, error: '' },
}

test('up fixtures match the frame types', () => {
  const seen = new Set<string>()
  for (const f of fixture('up.json')) {
    const exemplar = exemplars[f.type as UpFrame['type']]
    assert.ok(exemplar, `unknown up frame type ${String(f.type)}`)
    assert.deepEqual(
      Object.keys(f).sort(),
      Object.keys(exemplar).sort(),
      `keys of ${String(f.type)}`,
    )
    seen.add(f.type as string)
  }
  assert.deepEqual(
    [...seen].sort(),
    Object.keys(exemplars).sort(),
    'every up frame type has a fixture',
  )
})

test('auto mode is accepted, bypass never is', () => {
  const auto = { type: 'set_mode', mode: 'auto' }
  assert.deepEqual(parseDown(JSON.stringify(auto)), auto)
  const decision = { type: 'permission_decision', id: 'x', allow: true, mode: 'auto' }
  assert.deepEqual(parseDown(JSON.stringify(decision)), decision)
  assert.throws(() => parseDown(JSON.stringify({ type: 'set_mode', mode: 'bypassPermissions' })))
})
