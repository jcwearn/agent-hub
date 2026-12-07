import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, statSync } from 'node:fs'
import http from 'node:http'
import type { AddressInfo } from 'node:net'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { apiTarget, Forwarder, gitTarget } from './ghforward.ts'

test('maps gh requests for api.github.com, and nothing else', () => {
  assert.equal(
    apiTarget('api.github.com', '/repos/o/r/pulls?state=open'),
    '/api/repos/o/r/pulls?state=open',
  )
  assert.equal(apiTarget('API.github.com:443', '/user'), '/api/user')
  assert.equal(apiTarget('api.github.com', '/graphql'), '/graphql')
  assert.equal(apiTarget('api.github.com', '/graphqlx'), '/api/graphqlx')
  assert.equal(apiTarget('uploads.github.com', '/repos/o/r/releases/1/assets'), null)
  assert.equal(apiTarget('github.com', '/login'), null)
  assert.equal(apiTarget('evil.example', '/'), null)
  assert.equal(apiTarget(undefined, '/user'), null)
  assert.equal(apiTarget('api.github.com', 'http://evil.example/'), null)
})

test('maps git smart-HTTP for github.com, and nothing else', () => {
  const g = 'http://github.com'
  assert.equal(
    gitTarget(g + '/o/r.git/info/refs?service=git-upload-pack'),
    '/git/o/r.git/info/refs?service=git-upload-pack',
  )
  assert.equal(gitTarget(g + '/o/r/git-receive-pack'), '/git/o/r/git-receive-pack')
  assert.equal(
    gitTarget('HTTP://GitHub.com/o/r.git/git-upload-pack'),
    '/git/o/r.git/git-upload-pack',
  )
  assert.equal(gitTarget(g + '/o/r.git/HEAD'), null)
  assert.equal(gitTarget(g + '/o/r.git/objects/info/packs'), null)
  assert.equal(gitTarget(g + '/o/../info/refs'), null)
  assert.equal(gitTarget(g + '/../r/info/refs'), null)
  assert.equal(gitTarget(g + '/o/r/x/info/refs'), null)
  assert.equal(gitTarget('/o/r.git/info/refs'), null)
  assert.equal(gitTarget('http://github.com.evil.example/o/r/info/refs'), null)
  assert.equal(gitTarget('http://gitlab.com/o/r/info/refs'), null)
})

interface Seen {
  method: string
  url: string
  headers: http.IncomingHttpHeaders
  body: string
}

async function rig(t: import('node:test').TestContext) {
  const seen: Seen[] = []
  const proxy = http.createServer((req, res) => {
    let body = ''
    req.on('data', (c) => (body += c))
    req.on('end', () => {
      seen.push({ method: req.method!, url: req.url!, headers: req.headers, body })
      if (req.url!.includes('stream')) {
        res.writeHead(200, { 'content-type': 'text/plain' })
        res.write('part1 ')
        setTimeout(() => res.end('part2'), 20)
        return
      }
      res.writeHead(201, { 'content-type': 'application/json', 'x-github-request-id': 'abc' })
      res.end('{"ok":true}')
    })
  })
  await new Promise<void>((r) => proxy.listen(0, '127.0.0.1', r))
  const port = (proxy.address() as AddressInfo).port
  const socketPath = join(mkdtempSync(join(tmpdir(), 'ghfwd-')), 'gh.sock')
  const fwd = new Forwarder({
    proxyUrl: `http://127.0.0.1:${port}/github`,
    token: 'session-token',
    socketPath,
    gitPort: 0,
    log: () => {},
  })
  const gitPort = await fwd.start()
  t.after(async () => {
    await fwd.stop()
    proxy.closeAllConnections()
    await new Promise<void>((r) => proxy.close(() => r()))
  })
  return { seen, socketPath, gitPort, proxy }
}

function send(
  opts: http.RequestOptions,
  body?: string,
): Promise<{ status: number; headers: http.IncomingHttpHeaders; body: string }> {
  return new Promise((resolve, reject) => {
    const req = http.request(opts, (res) => {
      let b = ''
      res.on('data', (c) => (b += c))
      res.on('end', () => resolve({ status: res.statusCode!, headers: res.headers, body: b }))
    })
    req.on('error', reject)
    req.end(body)
  })
}

test("gh requests reach the proxy with the session token, not gh's", async (t) => {
  const { seen, socketPath } = await rig(t)
  const res = await send(
    {
      socketPath,
      method: 'POST',
      path: '/repos/o/r/pulls',
      headers: {
        host: 'api.github.com',
        authorization: 'token agent-hub-proxy',
        cookie: 'x=y',
        'content-type': 'application/json',
        'x-github-api-version': '2022-11-28',
      },
    },
    '{"title":"t"}',
  )
  assert.equal(res.status, 201)
  assert.equal(res.body, '{"ok":true}')
  assert.equal(res.headers['x-github-request-id'], 'abc')
  assert.equal(seen.length, 1)
  const s = seen[0]!
  assert.equal(s.method, 'POST')
  assert.equal(s.url, '/github/api/repos/o/r/pulls')
  assert.equal(s.headers.authorization, 'Bearer session-token')
  assert.equal(s.headers.cookie, undefined)
  assert.equal(s.headers['x-github-api-version'], '2022-11-28')
  assert.equal(s.body, '{"title":"t"}')
})

test('escapes in the path reach the proxy unchanged', async (t) => {
  const { seen, socketPath } = await rig(t)
  await send({
    socketPath,
    path: '/repos/o/r/pulls/%2e%2e/1/merge',
    headers: { host: 'api.github.com' },
  })
  assert.equal(seen[0]!.url, '/github/api/repos/o/r/pulls/%2e%2e/1/merge')
})

test("graphql goes to the proxy's graphql route", async (t) => {
  const { seen, socketPath } = await rig(t)
  await send(
    { socketPath, method: 'POST', path: '/graphql', headers: { host: 'api.github.com' } },
    '{"query":"{viewer{login}}"}',
  )
  assert.equal(seen[0]!.url, '/github/graphql')
})

test('gh requests for other hosts are refused here', async (t) => {
  const { seen, socketPath } = await rig(t)
  const res = await send({ socketPath, path: '/x', headers: { host: 'uploads.github.com' } })
  assert.equal(res.status, 403)
  assert.match(JSON.parse(res.body).message, /only api\.github\.com/)
  assert.equal(seen.length, 0)
})

test("git requests go to the proxy's git route", async (t) => {
  const { seen, gitPort } = await rig(t)
  const res = await send(
    {
      host: '127.0.0.1',
      port: gitPort,
      method: 'POST',
      path: 'http://github.com/o/r.git/git-receive-pack',
      headers: {
        'content-type': 'application/x-git-receive-pack-request',
        'git-protocol': 'version=2',
      },
    },
    '0000PACK',
  )
  assert.equal(res.status, 201)
  const s = seen[0]!
  assert.equal(s.url, '/github/git/o/r.git/git-receive-pack')
  assert.equal(s.headers.authorization, 'Bearer session-token')
  assert.equal(s.headers['git-protocol'], 'version=2')
  assert.equal(s.body, '0000PACK')

  const bad = await send({
    host: '127.0.0.1',
    port: gitPort,
    path: 'http://github.com/o/r.git/HEAD',
  })
  assert.equal(bad.status, 403)
  assert.equal(seen.length, 1)
})

test('responses stream through', async (t) => {
  const { socketPath } = await rig(t)
  const chunks: string[] = []
  await new Promise<void>((resolve, reject) => {
    const req = http.request(
      {
        socketPath,
        path: '/repos/o/r/actions/runs/1/logs/stream',
        headers: { host: 'api.github.com' },
      },
      (res) => {
        res.on('data', (c) => chunks.push(String(c)))
        res.on('end', resolve)
      },
    )
    req.on('error', reject)
    req.end()
  })
  assert.deepEqual(chunks, ['part1 ', 'part2'])
})

test('the socket is private to the session user', async (t) => {
  const { socketPath } = await rig(t)
  assert.equal(statSync(socketPath).mode & 0o777, 0o600)
})

test('an unreachable proxy answers 502', async (t) => {
  const { socketPath, proxy } = await rig(t)
  proxy.closeAllConnections()
  await new Promise<void>((r) => proxy.close(() => r()))
  const res = await send({ socketPath, path: '/user', headers: { host: 'api.github.com' } })
  assert.equal(res.status, 502)
})
