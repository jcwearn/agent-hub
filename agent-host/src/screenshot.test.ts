import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { link, mkdir, mkdtemp, readFile, realpath, symlink, writeFile } from 'node:fs/promises'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { maxImageBlock } from './attachments.ts'
import { attachScreenshot } from './mcp.ts'
import { readWorkspaceImage } from './screenshot.ts'

const png = Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 13])

async function workspace() {
  // realpath: macOS's tmpdir is under /var, a symlink to /private/var.
  const root = await realpath(await mkdtemp(join(tmpdir(), 'ws-')))
  const outside = await mkdtemp(join(tmpdir(), 'out-'))
  await mkdir(join(root, 'app/web/screenshots'), { recursive: true })
  await mkdir(join(root, '.home'), { recursive: true })
  await mkdir(join(root, 'app/.git'), { recursive: true })
  await writeFile(join(root, 'app/web/screenshots/a.png'), png)
  await writeFile(join(outside, 'secret.png'), png)
  return { root, outside }
}

const refused = async (root: string, p: string, why: RegExp) => {
  const r = await readWorkspaceImage(root, p)
  assert.ok('error' in r, `${p} should be refused`)
  assert.match(r.error, why)
}

test('a PNG inside the workspace is read, relative or absolute', async () => {
  const { root } = await workspace()
  for (const p of ['app/web/screenshots/a.png', join(root, 'app/web/screenshots/a.png')]) {
    const r = await readWorkspaceImage(root, p)
    assert.ok(!('error' in r))
    assert.equal(r.mimeType, 'image/png')
    assert.deepEqual(Buffer.from(r.data, 'base64'), png)
  }
})

test('paths outside the workspace are refused', async () => {
  const { root, outside } = await workspace()
  await refused(root, '../x.png', /not inside/)
  await refused(root, join(outside, 'secret.png'), /not inside/)
  await refused(root, 'app/../../x.png', /not inside/)
  await refused(root, '/proc/self/environ', /not inside/)
  await refused(root, '.', /not inside/)
})

test('symlinks are refused, at the leaf or on the way', async () => {
  const { root, outside } = await workspace()
  await symlink(join(outside, 'secret.png'), join(root, 'leaf.png'))
  await symlink(outside, join(root, 'dir'))
  await refused(root, 'leaf.png', /symlink/)
  await refused(root, 'dir/secret.png', /symlink/)
})

test('.home and any .git are refused', async () => {
  const { root } = await workspace()
  await writeFile(join(root, '.home/x.png'), png)
  await writeFile(join(root, 'app/.git/x.png'), png)
  await refused(root, '.home/x.png', /\.home or \.git/)
  await refused(root, 'app/.git/x.png', /\.home or \.git/)
})

test('non-images, FIFOs, directories and big files are refused', async () => {
  const { root } = await workspace()
  await writeFile(join(root, 'token.png'), 'ghp_notarealtoken')
  await writeFile(join(root, 'big.png'), Buffer.concat([png, Buffer.alloc(maxImageBlock)]))
  execFileSync('mkfifo', [join(root, 'pipe.png')])
  await refused(root, 'token.png', /not a PNG/)
  await refused(root, 'big.png', /over/)
  await refused(root, 'pipe.png', /not a regular file/)
  await refused(root, 'app', /not a regular file/)
  await refused(root, 'missing.png', /does not exist/)
})

test('a hard link is only as good as the sniff: text stays refused', async () => {
  const { root } = await workspace()
  await writeFile(join(root, '.home/hosts.yml'), 'oauth_token: notreal')
  await link(join(root, '.home/hosts.yml'), join(root, 'h.png'))
  await refused(root, 'h.png', /not a PNG/)
})

test('attach_screenshot returns the image, or an error with no bytes', async () => {
  const { root } = await workspace()
  const t = attachScreenshot(root)
  assert.equal(t.name, 'attach_screenshot')
  const ok = await t.handler({ path: 'app/web/screenshots/a.png' }, {})
  assert.equal(ok.isError, undefined)
  assert.deepEqual(ok.content[0], {
    type: 'image',
    data: png.toString('base64'),
    mimeType: 'image/png',
  })
  const bad = await t.handler({ path: '../etc/passwd' }, {})
  assert.equal(bad.isError, true)
  assert.equal(bad.content.length, 1)
  assert.equal(bad.content[0].type, 'text')
})

test('the image pins the playwright-core version the repo uses', async () => {
  const docker = await readFile(new URL('../Dockerfile', import.meta.url), 'utf8')
  const lock = JSON.parse(
    await readFile(new URL('../../package-lock.json', import.meta.url), 'utf8'),
  )
  const pinned = docker.match(/^ARG PLAYWRIGHT_VERSION=(\S+)$/m)?.[1]
  assert.equal(pinned, lock.packages['node_modules/playwright-core'].version)
})
