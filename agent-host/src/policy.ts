// The PreToolUse check on Bash commands: refuses the commands agent-hub never
// lets an agent run, with a reason the model can act on. This is a courtesy
// layer that fails fast and explains; the boundaries are the github-proxy and
// the cluster's RBAC, which hold whatever slips past a shell parser.
//
// A command line is split into every simple command it would run: across
// `&&`, `||`, `;`, `|`, `&` and newlines, inside `$(…)`, backticks and
// subshells, and through `bash -c`, `sh -c`, `eval` and wrappers such as
// `env`, `sudo` and `timeout`. Each one is checked on its own.

export interface Violation {
  /** A short stable name, recorded in the audit log. */
  rule: string
  /** Told to the model. */
  reason: string
}

/** Settings for the policy tier: the CLI's own deny rules, checked before any
 * hook. They catch the plain forms; the hook catches the rest. */
export const managedSettings = {
  disableAutoMode: 'disable' as const,
  permissions: {
    deny: [
      'Bash(gh pr merge)',
      'Bash(gh pr merge *)',
      'Bash(gh repo delete *)',
      'Bash(gh api -X DELETE *)',
      'Bash(gh api --method DELETE *)',
      'Bash(git push --force *)',
      'Bash(git push -f *)',
      'Bash(git push --delete *)',
      'Bash(git push -d *)',
      'Bash(git push --mirror *)',
      'Bash(kubectl get secret *)',
      'Bash(kubectl get secrets *)',
      'Bash(kubectl get secret)',
      'Bash(kubectl get secrets)',
      'Bash(helm get values *)',
      'Bash(helm get manifest *)',
      'Bash(helm get all *)',
    ],
  },
}

/** The first violation in a Bash command line, or null. */
export function checkCommand(line: string): Violation | null {
  for (const words of simpleCommands(line, 0)) {
    const v = checkWords(words)
    if (v) return v
  }
  return null
}

// ---- splitting ----

const maxDepth = 8
/** Stands for a line nested too deeply to check, which is refused. */
const tooDeep = '\0too-deep'

/** Every simple command in a line, as words with quotes removed. Text inside
 * `$(…)`, backticks and subshells is split as commands of its own. */
export function simpleCommands(line: string, depth: number): string[][] {
  if (depth > maxDepth) return [[tooDeep]]
  const out: string[][] = []
  let words: string[] = []
  let word = ''
  let inWord = false
  const endWord = () => {
    if (inWord) words.push(word)
    word = ''
    inWord = false
  }
  const endCommand = () => {
    endWord()
    if (words.length) out.push(...unwrap(words, depth))
    words = []
  }
  const nested = (body: string) => out.push(...simpleCommands(body, depth + 1))

  for (let i = 0; i < line.length; i++) {
    const c = line[i]!
    if (c === '\\') {
      if (i + 1 < line.length && line[i + 1] !== '\n') {
        word += line[i + 1]
        inWord = true
      }
      i++
    } else if (c === "'") {
      const end = line.indexOf("'", i + 1)
      const stop = end < 0 ? line.length : end
      word += line.slice(i + 1, stop)
      inWord = true
      i = stop
    } else if (c === '"') {
      i = doubleQuoted(line, i + 1, (s) => (word += s), nested)
      inWord = true
    } else if (c === '`') {
      const end = line.indexOf('`', i + 1)
      const stop = end < 0 ? line.length : end
      nested(line.slice(i + 1, stop))
      word += '$CMD'
      inWord = true
      i = stop
    } else if (c === '$' && line[i + 1] === '(') {
      const end = closing(line, i + 2)
      nested(line.slice(i + 2, end))
      word += '$CMD'
      inWord = true
      i = end
    } else if (c === '(' && !inWord) {
      endCommand()
      const end = closing(line, i + 1)
      nested(line.slice(i + 1, end))
      i = end
    } else if (c === '#' && !inWord) {
      const end = line.indexOf('\n', i)
      i = end < 0 ? line.length : end - 1
    } else if (';&|\n'.includes(c)) {
      endCommand()
    } else if (c === ' ' || c === '\t') {
      endWord()
    } else if ((c === '<' || c === '>') && (!inWord || /^[0-9]+$/.test(word))) {
      // A redirection (with its fd, as in 2>&1) and its target are not arguments.
      word = ''
      inWord = false
      while (line[i + 1] === '>' || line[i + 1] === '&') i++
      while (line[i + 1] === ' ') i++
      let j = i + 1
      while (j < line.length && !' \t;&|\n'.includes(line[j]!)) j++
      i = j - 1
    } else {
      word += c
      inWord = true
    }
  }
  endCommand()
  return out
}

/** Reads a double-quoted string from start; returns the closing quote's index. */
function doubleQuoted(
  line: string,
  start: number,
  add: (s: string) => void,
  nested: (body: string) => void,
): number {
  let i = start
  for (; i < line.length && line[i] !== '"'; i++) {
    const c = line[i]!
    if (c === '\\' && i + 1 < line.length) {
      add(line[i + 1]!)
      i++
    } else if (c === '$' && line[i + 1] === '(') {
      const end = closing(line, i + 2)
      nested(line.slice(i + 2, end))
      add('$CMD')
      i = end
    } else if (c === '`') {
      const end = line.indexOf('`', i + 1)
      const stop = end < 0 ? line.length : end
      nested(line.slice(i + 1, stop))
      add('$CMD')
      i = stop
    } else {
      add(c)
    }
  }
  return i
}

/** The index of the `)` closing a group opened just before start. */
function closing(line: string, start: number): number {
  let depth = 1
  for (let i = start; i < line.length; i++) {
    const c = line[i]
    if (c === '\\') i++
    else if (c === "'") {
      const end = line.indexOf("'", i + 1)
      i = end < 0 ? line.length : end
    } else if (c === '(') depth++
    else if (c === ')' && --depth === 0) return i
  }
  return line.length
}

const shells = new Set(['sh', 'bash', 'zsh', 'dash', 'ksh'])
/** Wrappers that run their arguments as a command, and how many of their own
 * leading non-option arguments to skip. */
const wrappers: Record<string, number> = {
  env: 0,
  command: 0,
  exec: 0,
  builtin: 0,
  nohup: 0,
  time: 0,
  sudo: 0,
  doas: 0,
  nice: 0,
  stdbuf: 0,
  setsid: 0,
  xargs: 0,
  watch: 0,
  timeout: 1,
}

/** Strips assignments and wrappers, and expands `sh -c` and `eval`. */
function unwrap(words: string[], depth: number): string[][] {
  let w = words
  for (let guard = 0; guard < 16 && w.length; guard++) {
    const first = basename(w[0]!)
    if (/^[A-Za-z_][A-Za-z0-9_]*=/.test(w[0]!)) {
      w = w.slice(1)
    } else if (first in wrappers) {
      let i = 1
      while (i < w.length && (w[i]!.startsWith('-') || /^[A-Za-z_][A-Za-z0-9_]*=/.test(w[i]!))) {
        // `-n 10`-style options: a bare number after an option is its value.
        if (/^-[a-z]$/.test(w[i]!) && /^[0-9]/.test(w[i + 1] ?? '')) i++
        i++
      }
      w = w.slice(i + wrappers[first]!)
    } else if (shells.has(first)) {
      const c = w.findIndex((x, i) => i > 0 && /^-[a-z]*c[a-z]*$/.test(x))
      if (c < 0 || c + 1 >= w.length) return [w]
      return simpleCommands(w[c + 1]!, depth + 1)
    } else if (first === 'eval') {
      return simpleCommands(w.slice(1).join(' '), depth + 1)
    } else {
      break
    }
  }
  return w.length ? [w] : []
}

function basename(path: string): string {
  return path.slice(path.lastIndexOf('/') + 1)
}

// ---- rules ----

function checkWords(words: string[]): Violation | null {
  if (words[0] === tooDeep)
    return {
      rule: 'too-deep',
      reason: 'agent-hub policy: this command nests shells too deeply to check. Run it flatter.',
    }
  const cmd = basename(words[0]!)
  const args = words.slice(1)
  switch (cmd) {
    case 'gh':
      return checkGh(args)
    case 'git':
      return checkGit(args)
    case 'kubectl':
      return checkKubectl(args)
    case 'helm':
      return checkHelm(args)
  }
  return null
}

/** The arguments that are not options, skipping the values of the options
 * named in withValue (given as `-n x`; `--opt=x` is one word anyway). */
function positionals(args: string[], withValue: Set<string>): string[] {
  const out: string[] = []
  for (let i = 0; i < args.length; i++) {
    const a = args[i]!
    if (withValue.has(a)) i++
    else if (!a.startsWith('-')) out.push(a)
  }
  return out
}

/** Whether words appear in order, next to each other, in pos. */
function has(pos: string[], ...words: string[]): boolean {
  return pos.some((_, i) => words.every((w, j) => pos[i + j] === w))
}

const ghValueOptions = new Set([
  '-R',
  '--repo',
  '-X',
  '--method',
  '-H',
  '--header',
  '-f',
  '-F',
  '--field',
  '--raw-field',
  '-q',
  '--jq',
  '-t',
  '--template',
  '-b',
  '--body',
  '--title',
  '-B',
  '--base',
])

function checkGh(args: string[]): Violation | null {
  const pos = positionals(args, ghValueOptions)
  if (has(pos, 'pr', 'merge'))
    return {
      rule: 'gh-pr-merge',
      reason:
        'agent-hub policy: agents never merge pull requests. Open the PR and leave the merge to a person.',
    }
  if (has(pos, 'repo', 'delete'))
    return { rule: 'gh-repo-delete', reason: 'agent-hub policy: agents never delete repositories.' }
  if (pos[0] === 'api') {
    for (let i = 0; i < args.length; i++) {
      const a = args[i]!
      const method =
        a === '-X' || a === '--method'
          ? args[i + 1]
          : a.startsWith('--method=')
            ? a.slice('--method='.length)
            : a.startsWith('-X') && a.length > 2
              ? a.slice(2)
              : undefined
      if (method?.toUpperCase() === 'DELETE')
        return {
          rule: 'gh-api-delete',
          reason: 'agent-hub policy: agents never send DELETE requests to the GitHub API.',
        }
    }
  }
  return null
}

/** git's global options that take a separate value. */
const gitValueOptions = new Set([
  '-C',
  '-c',
  '--git-dir',
  '--work-tree',
  '--namespace',
  '--exec-path',
])
/** git push options that take a separate value. */
const pushValueOptions = new Set(['-o', '--push-option', '--repo', '--receive-pack', '--exec'])

function checkGit(args: string[]): Violation | null {
  let i = 0
  while (i < args.length && args[i]!.startsWith('-')) {
    i += gitValueOptions.has(args[i]!) ? 2 : 1
  }
  if (args[i] !== 'push') return null
  const rest = args.slice(i + 1)

  let force = false
  let del = false
  const positional: string[] = []
  for (let j = 0; j < rest.length; j++) {
    const a = rest[j]!
    if (a === '--') {
      positional.push(...rest.slice(j + 1))
      break
    }
    if (pushValueOptions.has(a)) {
      j++
    } else if (a.startsWith('--')) {
      const name = a.split('=')[0]!
      if (name === '--force' || name === '--force-with-lease' || name === '--force-if-includes')
        force = true
      else if (name === '--delete' || name === '--prune') del = true
      else if (name === '--mirror')
        return {
          rule: 'git-push-mirror',
          reason:
            'agent-hub policy: agents never mirror-push, which rewrites and deletes branches.',
        }
    } else if (a.startsWith('-') && a.length > 1) {
      if (a.includes('f')) force = true
      if (a.includes('d')) del = true
      if (/^-[a-z]*o$/.test(a)) j++
    } else {
      positional.push(a)
    }
  }

  const refspecs = positional.slice(1)
  if (del || refspecs.some((r) => r.startsWith(':')))
    return {
      rule: 'git-push-delete',
      reason: 'agent-hub policy: agents never delete remote branches or tags.',
    }
  const forced = refspecs.filter((r) => r.startsWith('+'))
  if (!force && !forced.length) return null
  const targets = force ? refspecs : forced
  if (targets.length && targets.every((r) => isAgentBranch(destination(r)))) return null
  return {
    rule: 'git-push-force',
    reason:
      'agent-hub policy: force-pushes are allowed only to your own agent/* branches, named ' +
      'explicitly, e.g. `git push --force-with-lease origin agent/my-change`. Push other ' +
      'changes as new commits.',
  }
}

function destination(refspec: string): string {
  const r = refspec.replace(/^\+/, '')
  const colon = r.lastIndexOf(':')
  return colon < 0 ? r : r.slice(colon + 1)
}

function isAgentBranch(ref: string): boolean {
  return /^(refs\/heads\/)?agent\/[^\s]+$/.test(ref) && !ref.includes('..')
}

const kubectlValueOptions = new Set([
  '-n',
  '--namespace',
  '-l',
  '--selector',
  '-o',
  '--output',
  '-c',
  '--container',
  '--context',
  '--cluster',
  '--field-selector',
  '-f',
  '--filename',
  '--sort-by',
  '--kubeconfig',
])

function checkKubectl(args: string[]): Violation | null {
  const pos = positionals(args, kubectlValueOptions)
  const verb = pos.findIndex((a) => a === 'get' || a === 'edit')
  if (verb < 0) return null
  const resources = pos.slice(verb + 1).flatMap((a) => a.toLowerCase().split(','))
  if (resources.some((r) => /^secrets?(\.|\/|$)/.test(r)))
    return {
      rule: 'kubectl-get-secret',
      reason:
        'agent-hub policy: agents never read Kubernetes Secrets. Their names and keys are in ' +
        'the ExternalSecret manifests; values are only in Bitwarden.',
    }
  return null
}

const helmValueOptions = new Set([
  '-n',
  '--namespace',
  '--kube-context',
  '--kubeconfig',
  '--revision',
  '-o',
  '--output',
])

function checkHelm(args: string[]): Violation | null {
  const pos = positionals(args, helmValueOptions)
  if (['values', 'manifest', 'all'].some((what) => has(pos, 'get', what)))
    return {
      rule: 'helm-get-values',
      reason:
        "agent-hub policy: agents never read a release's rendered values or manifests, which " +
        'can hold secrets. Read the chart values in git instead.',
    }
  return null
}
