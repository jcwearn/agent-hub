import { test } from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { mkdirSync, mkdtempSync, symlinkSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { Files, maxRead } from './files.ts'

/** A workspace with a repo, hidden state, and links in and out. */
function workspace() {
  const outside = mkdtempSync(join(tmpdir(), 'outside-'))
  writeFileSync(join(outside, 'secret'), 'secret')
  const root = mkdtempSync(join(tmpdir(), 'ws-'))
  mkdirSync(join(root, 'app', 'src'), { recursive: true })
  writeFileSync(join(root, 'app', 'src', 'main.go'), 'package main\n')
  writeFileSync(join(root, 'app', 'README.md'), '# app\n')
  mkdirSync(join(root, '.home'))
  writeFileSync(join(root, '.home', '.netrc'), 'token')
  mkdirSync(join(root, '.agent-host'))
  symlinkSync(outside, join(root, 'escape'))
  symlinkSync(join(outside, 'secret'), join(root, 'app', 'secret-link'))
  symlinkSync(join(root, 'app', 'README.md'), join(root, 'readme-link'))
  return { root, files: new Files(root) }
}

const err = async (p: Promise<unknown>) => {
  try {
    await p
  } catch (e) {
    return (e as Error).message
  }
  assert.fail('expected a refusal')
}

test('paths that leave the workspace are refused', async () => {
  const { files } = workspace()
  assert.match(await err(files.list('..')), /outside the workspace/)
  assert.match(await err(files.list('app/../..')), /outside the workspace/)
  assert.match(await err(files.read('/etc/passwd')), /relative to the workspace/)
  assert.match(await err(files.list('escape')), /outside the workspace/)
  assert.match(await err(files.read('escape/secret')), /outside the workspace/)
  assert.match(await err(files.read('app/secret-link')), /outside the workspace/)
  assert.match(await err(files.read('app/\0x')), /NUL/)
  assert.match(await err(files.list('.home')), /not shown/)
  assert.match(await err(files.read('.home/.netrc')), /not shown/)
  // A link that stays inside is followed.
  assert.equal((await files.read('readme-link')).text, '# app\n')
})

test('a listing puts directories first and leaves out hidden state', async () => {
  const { files } = workspace()
  const root = await files.list('')
  assert.equal(root.path, '')
  assert.deepEqual(
    root.entries.map((e) => [e.name, e.type]),
    [
      ['app', 'dir'],
      ['escape', 'symlink'],
      ['readme-link', 'symlink'],
    ],
  )
  const app = await files.list('app/')
  assert.equal(app.path, 'app')
  assert.deepEqual(
    app.entries.map((e) => [e.name, e.type, e.size]),
    [
      ['src', 'dir', 0],
      ['README.md', 'file', 6],
      ['secret-link', 'symlink', 0],
    ],
  )
  assert.match(await err(files.list('app/README.md')), /not a directory/)
})

test('reading caps the size and spots binary files', async () => {
  const { root, files } = workspace()
  writeFileSync(join(root, 'app', 'big.txt'), 'x'.repeat(maxRead + 10))
  writeFileSync(join(root, 'app', 'img.bin'), Buffer.from([0x89, 0x50, 0, 1, 2]))
  const big = await files.read('app/big.txt')
  assert.equal(big.size, maxRead + 10)
  assert.equal(big.truncated, true)
  assert.equal(big.text.length, maxRead)
  const bin = await files.read('app/img.bin')
  assert.deepEqual([bin.binary, bin.text], [true, ''])
  assert.match(await err(files.read('app/src')), /not a file/)
})

test('answer turns a missing path or a refusal into an error', async () => {
  const { files } = workspace()
  assert.deepEqual(
    await files.answer({ type: 'files', id: '1', op: 'fs_read', path: 'app/nope' }),
    {
      error: 'app/nope: no such file or directory',
    },
  )
  assert.deepEqual(await files.answer({ type: 'files', id: '1', op: 'fs_list', path: '..' }), {
    error: '.. is outside the workspace',
  })
})

test('a diff shows changed and new files against HEAD', async () => {
  const { root, files } = workspace()
  const app = join(root, 'app')
  const git = (...args: string[]) =>
    execFileSync('git', args, {
      cwd: app,
      env: {
        ...process.env,
        GIT_AUTHOR_NAME: 't',
        GIT_AUTHOR_EMAIL: 't@example.com',
        GIT_COMMITTER_NAME: 't',
        GIT_COMMITTER_EMAIL: 't@example.com',
        GIT_CONFIG_GLOBAL: '/dev/null',
      },
    })
  git('init', '-q', '-b', 'agent/fix')
  git('add', 'src/main.go', 'README.md')
  git('commit', '-q', '-m', 'init')
  writeFileSync(join(app, 'src', 'main.go'), 'package main\n\nfunc main() {}\n')
  writeFileSync(join(app, 'NEW.md'), 'new file\n')

  const d = await files.diff('app')
  assert.equal(d.branch, 'agent/fix')
  assert.deepEqual(d.changes.map((c) => [c.status, c.path]).sort(), [
    [' M', 'src/main.go'],
    ['??', 'NEW.md'],
    ['??', 'secret-link'],
  ])
  assert.match(d.diff, /^diff --git a\/src\/main.go b\/src\/main.go/m)
  assert.match(d.diff, /^\+func main\(\) \{\}$/m)
  assert.match(d.diff, /^\+new file$/m)
  assert.ok(!d.diff.includes('secret\n+secret'), "a link's target is not read")
  assert.equal(d.truncated, false)

  assert.match(await err(files.diff('app/src')), /directory in the workspace/)
  assert.match(await err(files.diff('..')), /directory in the workspace/)
  mkdirSync(join(root, 'plain'))
  assert.match(await err(files.diff('plain')), /not a git repo/)
  assert.match(await err(files.diff('.home')), /not shown/)
})
