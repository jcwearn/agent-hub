// The thread's repos in the workspace: each cloned into /workspace/<name>,
// its skills linked into /workspace/.claude/skills as <name>-<skill>, and its
// CLAUDE.md imported by a generated /workspace/CLAUDE.md. The SDK finds
// neither a nested repo's skills nor its CLAUDE.md by itself (Phase 0, check
// 9): the links are picked up by a skills reload, the CLAUDE.md only by a new
// query.
import { execFile } from 'node:child_process'
import { existsSync } from 'node:fs'
import { lstat, mkdir, readFile, readdir, readlink, rm, symlink, writeFile } from 'node:fs/promises'
import { join } from 'node:path'

/** Runs git in dir: ok, and stdout, or stderr when it failed. */
export type Exec = (args: string[], dir: string) => Promise<{ ok: boolean; out: string }>

export const runGit: Exec = (args, dir) =>
  new Promise((done) =>
    execFile('git', args, { cwd: dir, timeout: 5 * 60_000 }, (err, out, errOut) =>
      done(
        err
          ? { ok: false, out: String(errOut || err.message).trim() }
          : { ok: true, out: String(out).trim() },
      ),
    ),
  )

export interface RepoState {
  repo: string
  /** The directory under the workspace, '' when it could not be checked out. */
  dir: string
  /** Why it could not be checked out, '' when it was. */
  error: string
}

export interface RepoSkill {
  /** What the agent calls it: the repo's directory, a dash, the skill's. */
  name: string
  repo: string
  description: string
}

export interface Checkout {
  repos: RepoState[]
  skills: RepoSkill[]
  /** The generated CLAUDE.md changed: only a new query reads it. */
  claudeMdChanged: boolean
}

const fullName = /^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+$/
/** The workspace's own directories, which a repo may not take. */
const reserved = new Set(['.home', '.claude', '.agent-host', '.attachments'])

/** owner/name for a repo agent-hub may check out, or false. */
export function validRepo(repo: string): boolean {
  if (!fullName.test(repo)) return false
  return repo.split('/').every((p) => p !== '.' && p !== '..')
}

const header =
  '<!-- Written by agent-hub whenever a repo is added to this thread. Edits are overwritten. -->'

export class Workspace {
  #root: string
  #git: Exec
  /** The thread's repos, in the order they were added. */
  #repos: RepoState[] = []

  constructor(root: string, git: Exec = runGit) {
    this.#root = root
    this.#git = git
  }

  /** Checks out repos not checked out yet, then relinks every repo's skills
   * and rewrites CLAUDE.md. */
  async checkout(repos: string[]): Promise<Checkout> {
    for (const repo of repos) {
      const known = this.#repos.find((r) => r.repo.toLowerCase() === repo.toLowerCase())
      if (known?.dir) continue
      const state = await this.#clone(repo)
      if (known) Object.assign(known, state)
      else this.#repos.push(state)
    }
    const skills = await this.#linkSkills()
    const claudeMdChanged = await this.#writeClaudeMd()
    return { repos: this.#repos.map((r) => ({ ...r })), skills, claudeMdChanged }
  }

  async #clone(repo: string): Promise<RepoState> {
    const fail = (error: string): RepoState => ({ repo, dir: '', error: error.slice(0, 4000) })
    if (!validRepo(repo)) return fail(`${repo} is not owner/name`)
    const dir = repo.split('/')[1]
    if (reserved.has(dir)) return fail(`${dir} is a directory agent-hub keeps for itself`)
    const path = join(this.#root, dir)
    if (existsSync(join(path, '.git'))) {
      const url = await this.#git(['remote', 'get-url', 'origin'], path)
      if (
        url.ok &&
        url.out
          .replace(/\.git$/, '')
          .toLowerCase()
          .endsWith(`/${repo.toLowerCase()}`)
      )
        return { repo, dir, error: '' }
      return fail(`/workspace/${dir} is already a checkout of another repo`)
    }
    if (existsSync(path)) return fail(`/workspace/${dir} already exists and is not a git checkout`)
    const cloned = await this.#git(
      ['clone', '--quiet', `https://github.com/${repo}.git`, dir],
      this.#root,
    )
    if (!cloned.ok) {
      await rm(path, { recursive: true, force: true })
      return fail(`git clone failed: ${cloned.out.split('\n').pop() ?? ''}`)
    }
    return { repo, dir, error: '' }
  }

  /** Links each repo's skills, and removes links to skills that are gone. */
  async #linkSkills(): Promise<RepoSkill[]> {
    const linkDir = join(this.#root, '.claude', 'skills')
    await mkdir(linkDir, { recursive: true })
    const skills: RepoSkill[] = []
    const wanted = new Map<string, string>()
    for (const r of this.#repos) {
      if (!r.dir) continue
      const from = join(this.#root, r.dir, '.claude', 'skills')
      const entries = await readdir(from, { withFileTypes: true }).catch(() => [])
      for (const e of entries) {
        if (!e.isDirectory() || !existsSync(join(from, e.name, 'SKILL.md'))) continue
        const name = `${r.dir}-${e.name}`
        wanted.set(name, join(from, e.name))
        const md = await readFile(join(from, e.name, 'SKILL.md'), 'utf8').catch(() => '')
        skills.push({ name, repo: r.repo, description: description(md) })
      }
    }
    const repoDirs = this.#repos.filter((r) => r.dir).map((r) => join(this.#root, r.dir) + '/')
    for (const name of await readdir(linkDir)) {
      const link = join(linkDir, name)
      if (!(await lstat(link)).isSymbolicLink()) continue
      const target = await readlink(link)
      if (wanted.get(name) === target) {
        wanted.delete(name)
        continue
      }
      // Only links into a repo are agent-hub's to remove.
      if (wanted.has(name) || repoDirs.some((d) => target.startsWith(d))) await rm(link)
    }
    for (const [name, target] of wanted)
      await symlink(target, join(linkDir, name)).catch((err) =>
        console.error(`workspace: link ${name}: ${String(err)}`),
      )
    return skills
  }

  /** Rewrites CLAUDE.md, and says whether it changed. */
  async #writeClaudeMd(): Promise<boolean> {
    const ready = this.#repos.filter((r) => r.dir)
    if (!ready.length) return false
    const lines = [
      header,
      '# Workspace',
      '',
      "This thread's repos are checked out here, each in its own directory. Work inside a repo's " +
        'directory. To work in another repo, use the checkout_repo tool.',
      '',
      'When you open or update a pull request, end your final message with its URL, so the ' +
        'person reviewing it can open it from the thread. If you need it merged before going on, ' +
        'call the await_merge tool and end your turn, instead of asking the user to type "merged".',
      '',
      'Keep the context small: every tool result stays in it for the rest of the session. ' +
        'Read files with Read (with offset and limit for large ones) and search with Grep and Glob, ' +
        'not cat, sed, head, grep or find through Bash. Narrow git output: `git status --short`, ' +
        '`git diff --stat`, `git log --oneline -n 20`, and path filters. For a broad search across ' +
        'many files, use an Explore subagent so only its conclusion comes back.',
      '',
      'For a UI change, take screenshots (`make screenshots` where the repo has it; Chromium is ' +
        'installed) and show the few that matter with the attach_screenshot tool. Put them in the ' +
        'pull request too: push them alone to a `screenshots/pr-<number>` branch and embed them in ' +
        'its body as `https://github.com/<owner>/<repo>/raw/screenshots/pr-<number>/<file>`.',
      '',
      ...ready.map((r) => `- \`${r.dir}/\`: ${r.repo}`),
    ]
    for (const r of ready) {
      const md = ['CLAUDE.md', join('.claude', 'CLAUDE.md')].find((f) =>
        existsSync(join(this.#root, r.dir, f)),
      )
      if (md) lines.push('', `## ${r.repo}`, '', `@${r.dir}/${md}`)
    }
    const text = lines.join('\n') + '\n'
    const path = join(this.#root, 'CLAUDE.md')
    if ((await readFile(path, 'utf8').catch(() => '')) === text) return false
    await writeFile(path, text)
    return true
  }
}

/** A SKILL.md's frontmatter description, or ''. */
export function description(md: string): string {
  const front = /^---\r?\n([\s\S]*?)\r?\n---/.exec(md)?.[1] ?? ''
  const d = /^description:\s*(.*)$/m.exec(front)?.[1]?.trim() ?? ''
  return d.replace(/^(["'])(.*)\1$/, '$2').slice(0, 1000)
}
