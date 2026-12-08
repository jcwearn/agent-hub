import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtemp, readFile, readdir } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { controllerAttachments, maxImageBlock, messageContent, safeName } from './attachments.ts'

const bytes = (s: string) => new TextEncoder().encode(s)

test('without attachments the content is the text', async () => {
  assert.equal(await messageContent('/nowhere', 1, 'hi', [], async () => bytes('')), 'hi')
})

test('images become image blocks, every file is saved and listed', async () => {
  const ws = await mkdtemp(join(tmpdir(), 'att-'))
  const files: Record<number, Uint8Array> = { 7: bytes('png'), 8: bytes('log line'), 9: bytes('x') }
  const content = await messageContent(
    ws,
    43,
    'why?',
    [
      { id: 7, name: 'shot.png', mediaType: 'image/png', size: 3 },
      { id: 8, name: '../../etc/build.log', mediaType: 'text/plain', size: 8 },
      { id: 9, name: 'shot.png', mediaType: 'application/octet-stream', size: 1 },
      { id: 10, name: 'gone.txt', mediaType: 'text/plain', size: 1 },
    ],
    async (id) => {
      if (!files[id]) throw new Error('agent-hub answered 404')
      return files[id]
    },
  )
  assert.ok(Array.isArray(content))
  const [image, text] = content as Array<Record<string, any>>
  assert.deepEqual(image, {
    type: 'image',
    source: {
      type: 'base64',
      media_type: 'image/png',
      data: Buffer.from('png').toString('base64'),
    },
  })
  assert.equal(text.type, 'text')
  const dir = join(ws, '.attachments', '43')
  assert.match(text.text, /^why\?\n\nAttached files, saved in the workspace:\n/)
  assert.ok(text.text.includes(`${join(dir, 'shot.png')} (image/png, 3 B), shown above`))
  assert.ok(text.text.includes(`${join(dir, 'build.log')} (text/plain, 8 B)`))
  assert.ok(text.text.includes(`${join(dir, '9-shot.png')}`), 'a repeated name is kept apart')
  assert.ok(text.text.includes('gone.txt: could not be fetched'))
  assert.deepEqual((await readdir(dir)).sort(), ['9-shot.png', 'build.log', 'shot.png'])
  assert.equal(await readFile(join(dir, 'build.log'), 'utf8'), 'log line')
})

test('a big image is only saved, and attachments alone still make a message', async () => {
  const ws = await mkdtemp(join(tmpdir(), 'att-'))
  const content = (await messageContent(
    ws,
    1,
    '',
    [{ id: 1, name: 'huge.jpg', mediaType: 'image/jpeg', size: maxImageBlock + 1 }],
    async () => new Uint8Array(maxImageBlock + 1),
  )) as Array<{ type: string; text?: string }>
  assert.deepEqual(
    content.map((b) => b.type),
    ['text'],
  )
  assert.match(content[0].text!, /^Attached files/)
  assert.match(content[0].text!, /too big to show: open the file/)
})

test('safeName keeps the last element and never a hidden or empty name', () => {
  assert.equal(safeName('../../a.txt', 1), 'a.txt')
  assert.equal(safeName('C:\\x\\b.txt', 1), 'b.txt')
  assert.equal(safeName('.bashrc', 1), '_.bashrc')
  assert.equal(safeName('..', 4), 'attachment-4')
  assert.equal(safeName('', 5), 'attachment-5')
})

test('controllerAttachments fetches with the session token over http(s)', async () => {
  const calls: [string, RequestInit | undefined][] = []
  const get = controllerAttachments('wss://hub.example:8081/session/ws', 'tok', (async (
    url: URL,
    init?: RequestInit,
  ) => {
    calls.push([String(url), init])
    return new Response(url.pathname.endsWith('/7') ? 'data' : 'nope', {
      status: url.pathname.endsWith('/7') ? 200 : 404,
    })
  }) as typeof fetch)
  assert.deepEqual(await get(7), bytes('data'))
  assert.equal(calls[0][0], 'https://hub.example:8081/session/attachments/7')
  assert.deepEqual(calls[0][1]?.headers, { Authorization: 'Bearer tok' })
  await assert.rejects(get(8), /404/)
})
