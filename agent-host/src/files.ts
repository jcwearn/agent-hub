// The workspace as the UI's file browser and diff view see it: directory
// listings, file contents and each repo's uncommitted changes. Every path is
// resolved, symlinks included, and refused unless it stays in the workspace.
import { execFile } from 'node:child_process'
import { lstat, open, readdir, realpath, stat } from 'node:fs/promises'
import { isAbsolute, join, relative, resolve, sep } from 'node:path'
import type { FilesFrame } from './protocol.ts'

/** The most of a file fs_read returns, and of a diff git_diff does. */
export const maxRead = 512 * 1024
export const maxDiff = 1024 * 1024
/** The most entries one listing returns, and untracked files one diff shows. */
export const maxEntries = 1000
const maxUntracked = 50

/** Workspace directories the browser never shows: the session's home and
 * agent-host's own state. */
const hidden = new Set(['.home', '.agent-host'])

export class FilesError extends Error {}

export interface Entry {
  name: string
  type: 'dir' | 'file' | 'symlink' | 'other'
  size: number
}

export interface Change {
  path: string
  /** git status's two letters, e.g. " M", "A ", "??". */
  status: string
}

/** Runs git in dir, returning stdout; ok lists the exit codes that are not
 * failures. */
export type Git = (args: string[], dir: string, ok?: number[]) => Promise<string>

const runGit: Git = (args, dir, ok = [0]) =>
  new Promise((done, fail) =>
    execFile(
      'git',
      ['-c', 'core.fsmonitor=false', ...args],
      { cwd: dir, timeout: 10000, maxBuffer: 8 * maxDiff, encoding: 'utf8' },
      (err, out, errOut) => {
        const code = err ? (typeof err.code === 'number' ? err.code : -1) : 0
        if (ok.includes(code)) done(out)
        else fail(new FilesError(String(errOut).trim() || String(err)))
      },
    ),
  )

export class Files {
  #root: string
  #git: Git

  constructor(root: string, git: Git = runGit) {
    this.#root = root
    this.#git = git
  }

  /** Answers a files frame: its result, or the reason for none. */
  async answer(f: FilesFrame): Promise<{ result: object } | { error: string }> {
    try {
      switch (f.op) {
        case 'fs_list':
          return { result: await this.list(f.path ?? '') }
        case 'fs_read':
          return { result: await this.read(f.path ?? '') }
        case 'git_diff':
          return { result: await this.diff(f.repo ?? '') }
      }
    } catch (err) {
      if (err instanceof FilesError) return { error: err.message }
      const code = (err as NodeJS.ErrnoException).code
      if (code === 'ENOENT' || code === 'ENOTDIR')
        return { error: `${f.path ?? f.repo}: no such file or directory` }
      return { error: String(err) }
    }
  }

  /** The real path of p (relative to the workspace) and its path relative
   * to the workspace's real path, refusing anything outside it. */
  async #resolve(p: string): Promise<{ abs: string; rel: string }> {
    if (p.includes('\0')) throw new FilesError('the path has a NUL byte')
    if (isAbsolute(p)) throw new FilesError(`${p}: give a path relative to the workspace`)
    const root = await realpath(this.#root)
    const abs = await realpath(resolve(root, p))
    const rel = relative(root, abs)
    if (rel === '..' || rel.startsWith(`..${sep}`) || isAbsolute(rel)) {
      throw new FilesError(`${p} is outside the workspace`)
    }
    if (hidden.has(rel.split(sep)[0])) throw new FilesError(`${p} is not shown`)
    return { abs, rel: rel.split(sep).join('/') }
  }

  async list(p: string): Promise<{ path: string; entries: Entry[]; truncated: boolean }> {
    const { abs, rel } = await this.#resolve(p)
    if (!(await stat(abs)).isDirectory()) throw new FilesError(`${p} is not a directory`)
    const dirents = await readdir(abs, { withFileTypes: true })
    const entries: Entry[] = []
    for (const d of dirents) {
      if (rel === '' && hidden.has(d.name)) continue
      const type = d.isDirectory()
        ? 'dir'
        : d.isFile()
          ? 'file'
          : d.isSymbolicLink()
            ? 'symlink'
            : 'other'
      const size =
        type === 'file' ? ((await lstat(join(abs, d.name)).catch(() => null))?.size ?? 0) : 0
      entries.push({ name: d.name, type, size })
    }
    entries.sort((a, b) =>
      (a.type === 'dir') === (b.type === 'dir')
        ? a.name.localeCompare(b.name)
        : a.type === 'dir'
          ? -1
          : 1,
    )
    return {
      path: rel,
      entries: entries.slice(0, maxEntries),
      truncated: entries.length > maxEntries,
    }
  }

  async read(p: string): Promise<{
    path: string
    size: number
    truncated: boolean
    binary: boolean
    text: string
  }> {
    const { abs, rel } = await this.#resolve(p)
    const st = await stat(abs)
    if (!st.isFile()) throw new FilesError(`${p} is not a file`)
    const fh = await open(abs, 'r')
    try {
      const buf = Buffer.alloc(Math.min(st.size, maxRead))
      const { bytesRead } = await fh.read(buf, 0, buf.length, 0)
      const data = buf.subarray(0, bytesRead)
      const binary = data.subarray(0, 8000).includes(0)
      return {
        path: rel,
        size: st.size,
        truncated: st.size > maxRead,
        binary,
        text: binary ? '' : data.toString('utf8'),
      }
    } finally {
      await fh.close()
    }
  }

  /** A repo's branch, changed files and diff against HEAD, new files
   * included. */
  async diff(repo: string): Promise<{
    repo: string
    branch: string
    changes: Change[]
    diff: string
    truncated: boolean
  }> {
    if (!/^[A-Za-z0-9._-]+$/.test(repo) || repo === '.' || repo === '..') {
      throw new FilesError(`${repo}: name a repo by its directory in the workspace`)
    }
    const { abs, rel } = await this.#resolve(repo)
    if (rel.includes('/') || rel === '')
      throw new FilesError(`${repo} is not a repo in the workspace`)
    const top = (await this.#git(['rev-parse', '--show-toplevel'], abs).catch(() => '')).trim()
    if (!top || (await realpath(top)) !== abs) throw new FilesError(`${repo} is not a git repo`)

    const branch = (
      await this.#git(['rev-parse', '--abbrev-ref', 'HEAD'], abs).catch(() => '')
    ).trim()
    const status = await this.#git(
      ['--no-optional-locks', 'status', '--porcelain=v1', '-z', '--untracked-files=all'],
      abs,
    )
    const changes: Change[] = []
    const parts = status.split('\0')
    for (let i = 0; i < parts.length; i++) {
      const entry = parts[i]
      if (entry.length < 4) continue
      const code = entry.slice(0, 2)
      changes.push({ path: entry.slice(3), status: code })
      // A rename or copy is followed by its original path.
      if (code[0] === 'R' || code[0] === 'C') i++
    }

    const head = await this.#git(['rev-parse', '--verify', '-q', 'HEAD'], abs, [0, 1])
    let diff = await this.#git(
      ['diff', ...(head.trim() ? ['HEAD'] : ['--cached']), '--no-color', '--no-ext-diff', '-M'],
      abs,
    )
    const untracked = changes.filter((c) => c.status === '??')
    for (const c of untracked.slice(0, maxUntracked)) {
      if (diff.length > maxDiff) break
      diff += await this.#git(
        ['diff', '--no-index', '--no-color', '--no-ext-diff', '--', '/dev/null', c.path],
        abs,
        [0, 1],
      ).catch(() => '')
    }
    const truncated = diff.length > maxDiff || untracked.length > maxUntracked
    return { repo: rel, branch, changes, diff: diff.slice(0, maxDiff), truncated }
  }
}
