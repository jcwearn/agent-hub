import { test } from 'node:test'
import assert from 'node:assert/strict'
import {
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readlinkSync,
  readdirSync,
  writeFileSync,
  existsSync,
} from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { type Exec, Workspace, description, validRepo } from './workspace.ts'

/** A fake git whose clone makes a repo from a fixture: files by path. */
function fakeGit(root: string, repos: Record<string, Record<string, string> | 'fail'>) {
  const calls: string[][] = []
  const remotes = new Map<string, string>()
  const git: Exec = async (args, dir) => {
    calls.push(args)
    if (args[0] === 'clone') {
      const url = args[2]
      const repo = /github\.com\/(.+)\.git$/.exec(url)![1]
      const files = repos[repo]
      const path = join(dir, args[3])
      if (files === undefined || files === 'fail') {
        mkdirSync(path, { recursive: true })
        return { ok: false, out: 'Cloning into x...\nfatal: repository not found' }
      }
      mkdirSync(join(path, '.git'), { recursive: true })
      for (const [f, text] of Object.entries(files)) {
        mkdirSync(join(path, f, '..'), { recursive: true })
        writeFileSync(join(path, f), text)
      }
      remotes.set(path, `https://github.com/${repo}.git`)
      return { ok: true, out: '' }
    }
    if (args[0] === 'remote') {
      const url = remotes.get(dir)
      return url ? { ok: true, out: url } : { ok: false, out: 'no remote' }
    }
    return { ok: false, out: `unexpected git ${args.join(' ')}` }
  }
  return { git, calls, root }
}

const skill = (d: string) => `---\nname: x\ndescription: "${d}"\n---\nBody`

test('checks out repos, links their skills and imports their CLAUDE.md', async () => {
  const root = mkdtempSync(join(tmpdir(), 'ws-'))
  const { git, calls } = fakeGit(root, {
    'octo/app': {
      'CLAUDE.md': 'app rules',
      '.claude/skills/deploy/SKILL.md': skill('Deploys the app'),
      '.claude/skills/notes/README.md': 'not a skill',
    },
    'octo/infra': {
      '.claude/CLAUDE.md': 'infra rules',
      '.claude/skills/render/SKILL.md': skill('Renders'),
    },
    'octo/docs': {},
    'octo/gone': 'fail',
  })
  const ws = new Workspace(root, git)

  let r = await ws.checkout(['octo/app'])
  assert.deepEqual(r.repos, [{ repo: 'octo/app', dir: 'app', error: '' }])
  assert.deepEqual(r.skills, [
    { name: 'app-deploy', repo: 'octo/app', description: 'Deploys the app' },
  ])
  assert.equal(r.claudeMdChanged, true)
  assert.equal(
    readlinkSync(join(root, '.claude/skills/app-deploy')),
    join(root, 'app/.claude/skills/deploy'),
  )
  const md = readFileSync(join(root, 'CLAUDE.md'), 'utf8')
  assert.match(md, /- `app\/`: octo\/app/)
  assert.match(md, /end your final message with its URL/)
  assert.match(md, /Read \(with offset and limit/)
  assert.match(md, /git diff --stat/)
  assert.match(md, /Explore subagent/)
  assert.match(md, /^@app\/CLAUDE\.md$/m)

  // The same again: nothing cloned, nothing changed.
  r = await ws.checkout(['OCTO/APP'])
  assert.equal(r.claudeMdChanged, false)
  assert.equal(calls.filter((c) => c[0] === 'clone').length, 1)

  r = await ws.checkout(['octo/infra', 'octo/docs', 'octo/gone'])
  assert.deepEqual(
    r.repos.map((x) => [x.repo, x.dir, x.error]),
    [
      ['octo/app', 'app', ''],
      ['octo/infra', 'infra', ''],
      ['octo/docs', 'docs', ''],
      ['octo/gone', '', 'git clone failed: fatal: repository not found'],
    ],
  )
  assert.deepEqual(
    r.skills.map((s) => s.name),
    ['app-deploy', 'infra-render'],
  )
  assert.equal(r.claudeMdChanged, true)
  const md2 = readFileSync(join(root, 'CLAUDE.md'), 'utf8')
  assert.match(md2, /^@infra\/\.claude\/CLAUDE\.md$/m)
  assert.doesNotMatch(md2, /@docs\//, 'a repo without a CLAUDE.md is listed, not imported')
  assert.match(md2, /- `docs\/`: octo\/docs/)
  assert.ok(!existsSync(join(root, 'gone')), 'a failed clone leaves nothing behind')
})

test('a fresh Workspace over an existing checkout reuses it, and drops links to removed skills', async () => {
  const root = mkdtempSync(join(tmpdir(), 'ws-'))
  const fake = fakeGit(root, {
    'octo/app': {
      '.claude/skills/a/SKILL.md': skill('A'),
      '.claude/skills/b/SKILL.md': skill('B'),
    },
  })
  await new Workspace(root, fake.git).checkout(['octo/app'])
  // Someone else's link stays.
  writeFileSync(join(root, 'elsewhere'), '')
  const { symlinkSync, rmSync } = await import('node:fs')
  symlinkSync(join(root, 'elsewhere'), join(root, '.claude/skills/mine'))
  rmSync(join(root, 'app/.claude/skills/b'), { recursive: true })

  // After a pod restart: a new Workspace, the checkout still on the PVC.
  const again = new Workspace(root, fake.git)
  const r = await again.checkout(['octo/app'])
  assert.deepEqual(r.repos, [{ repo: 'octo/app', dir: 'app', error: '' }])
  assert.equal(fake.calls.filter((c) => c[0] === 'clone').length, 1)
  assert.deepEqual(readdirSync(join(root, '.claude/skills')).sort(), ['app-a', 'mine'])
})

test('refuses names that would leave the workspace or take its own directories', async () => {
  const root = mkdtempSync(join(tmpdir(), 'ws-'))
  mkdirSync(join(root, 'taken'))
  const { git, calls } = fakeGit(root, {})
  const r = await new Workspace(root, git).checkout(['octo/..', 'octo/.home', 'octo/taken', 'nope'])
  assert.deepEqual(
    r.repos.map((x) => x.dir),
    ['', '', '', ''],
  )
  assert.ok(r.repos.every((x) => x.error))
  assert.equal(calls.length, 0)
  assert.equal(r.claudeMdChanged, false)
  assert.ok(!existsSync(join(root, 'CLAUDE.md')))
  assert.equal(validRepo('octo/app.js'), true)
  assert.equal(validRepo('octo/../x'), false)
})

test('description reads the frontmatter', () => {
  assert.equal(description(skill('Deploys')), 'Deploys')
  assert.equal(description('---\ndescription: plain words\n---\n'), 'plain words')
  assert.equal(description('no frontmatter\ndescription: x'), '')
})
