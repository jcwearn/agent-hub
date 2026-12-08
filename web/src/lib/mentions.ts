// @repo and /skill in the message box: the token being typed, what it can
// complete to, and the repos a message names.

export interface Token {
  trigger: '@' | '/'
  /** What follows the trigger, up to the caret. */
  query: string
  /** Where the trigger is in the text. */
  start: number
}

/** The @ or / token the caret is at the end of, if any. / counts only at the
 * start of the message, as Claude Code's commands do. */
export function activeToken(text: string, caret: number): Token | null {
  const before = text.slice(0, caret)
  const m = /(^|\s)([@/])([\w./-]*)$/.exec(before)
  if (!m) return null
  const start = before.length - m[2].length - m[3].length
  const trigger = m[2] as '@' | '/'
  if (trigger === '/' && before.slice(0, start).trim() !== '') return null
  return { trigger, query: m[3], start }
}

/** Replaces the token with value and a space; returns the text and where the
 * caret goes. */
export function complete(
  text: string,
  caret: number,
  token: Token,
  value: string,
): { text: string; caret: number } {
  const insert = `${token.trigger}${value} `
  const after = text.slice(caret).replace(/^\S*/, '').replace(/^ /, '')
  return {
    text: text.slice(0, token.start) + insert + after,
    caret: token.start + insert.length,
  }
}

/** How a repo is written after @: its name alone when no other repo has it,
 * owner/name otherwise. */
export function mentionName(fullName: string, all: string[]): string {
  const name = fullName.split('/')[1] ?? fullName
  const same = all.filter((r) => r.split('/')[1]?.toLowerCase() === name.toLowerCase())
  return same.length === 1 ? name : fullName
}

/** The repos (full names) a message names with @, among those it can name.
 * Anything else after an @ (an email, a handle) is left alone. */
export function mentionedRepos(text: string, repos: string[]): string[] {
  const found: string[] = []
  for (const m of text.matchAll(/(?:^|\s)@([\w.-]+(?:\/[\w.-]+)?)/g)) {
    const want = m[1].replace(/[.]+$/, '').toLowerCase()
    const hit = want.includes('/')
      ? repos.find((r) => r.toLowerCase() === want)
      : (() => {
          const same = repos.filter((r) => r.split('/')[1]?.toLowerCase() === want)
          return same.length === 1 ? same[0] : undefined
        })()
    if (hit && !found.includes(hit)) found.push(hit)
  }
  return found
}

/** Up to limit options whose value contains the query, those starting with
 * it first. */
export function matches<T>(options: T[], query: string, value: (o: T) => string, limit = 8): T[] {
  const q = query.toLowerCase()
  const scored = options
    .map((o) => ({ o, at: value(o).toLowerCase().indexOf(q) }))
    .filter((x) => x.at >= 0)
  scored.sort(
    (a, b) => Number(a.at !== 0) - Number(b.at !== 0) || value(a.o).localeCompare(value(b.o)),
  )
  return scored.slice(0, limit).map((x) => x.o)
}
