// What the permission-style cards read from a request's input, kept apart
// from the components so they can be tested on their own.

/** The rules "don't ask again" would add, as Claude Code writes them, e.g.
 * Bash(npm test:*). Only allow rules count: the host applies nothing else. */
export function rememberedRules(suggestions: unknown[] | undefined): string[] {
  const rules: string[] = []
  for (const raw of suggestions ?? []) {
    const s = raw as { type?: string; behavior?: string; rules?: unknown }
    if ((s.type !== 'addRules' && s.type !== 'replaceRules') || s.behavior !== 'allow') continue
    if (!Array.isArray(s.rules)) continue
    for (const r of s.rules as { toolName?: unknown; ruleContent?: unknown }[]) {
      if (typeof r.toolName !== 'string') continue
      rules.push(typeof r.ruleContent === 'string' ? `${r.toolName}(${r.ruleContent})` : r.toolName)
    }
  }
  return rules
}

/** A plan longer than this many lines shows clipped, with "Show all". */
export const PLAN_LINES = 14

/** Whether a plan is long enough to clip: by lines, or as much text as that
 * many lines would wrap to. */
export function isLong(text: string): boolean {
  return text.split('\n').length > PLAN_LINES || text.length > PLAN_LINES * 90
}

/** The plan ExitPlanMode presents, as its input carries it. */
export function planText(input: Record<string, unknown>): string {
  if (typeof input.plan === 'string' && input.plan.trim()) return input.plan
  if (typeof input.planFilePath === 'string') return `The plan is in \`${input.planFilePath}\`.`
  return 'The agent finished planning.'
}

interface Option {
  label: string
  description?: string
  preview?: string
}

export interface Question {
  question: string
  header?: string
  options: Option[]
  multiSelect?: boolean
}

/** AskUserQuestion's questions, skipping anything malformed. */
export function questionsOf(input: Record<string, unknown>): Question[] {
  if (!Array.isArray(input.questions)) return []
  return input.questions.flatMap((raw): Question[] => {
    const q = raw as Record<string, unknown>
    if (typeof q.question !== 'string') return []
    const options = Array.isArray(q.options)
      ? (q.options as Record<string, unknown>[])
          .filter((o) => typeof o.label === 'string')
          .map((o) => ({
            label: o.label as string,
            description: typeof o.description === 'string' ? o.description : undefined,
            preview: typeof o.preview === 'string' ? o.preview : undefined,
          }))
      : []
    return [
      {
        question: q.question,
        header: typeof q.header === 'string' ? q.header : undefined,
        options,
        multiSelect: q.multiSelect === true,
      },
    ]
  })
}

/** Stands for the "Other" choice in a question's selection. */
export const OTHER = '\u0000other'

export interface Answer {
  picked: string[]
  other: string
}

/** The answer to one question, as Claude Code sends it: the chosen labels,
 * comma-separated, with "Other" replaced by what was typed. Empty if
 * unanswered. */
export function answerText(a: Answer): string {
  return a.picked
    .map((p) => (p === OTHER ? a.other.trim() : p))
    .filter(Boolean)
    .join(', ')
}

/** The deny message for "Chat about this", as Claude Code words it: the
 * answers so far, which the agent keeps, and the questions still open, with
 * the one the user picked marked. focus past the last question means the
 * user chose it from the summary, with everything answered. */
export function chatMessage(questions: Question[], answers: Answer[], focus: number): string {
  const answered = questions.flatMap((q, i) => {
    const text = answerText(answers[i]!)
    return text ? [`- "${q.question}" → ${text}`] : []
  })
  const open = questions.flatMap((q, i) =>
    answerText(answers[i]!)
      ? []
      : [`- "${q.question}"${i === focus ? ' ← the one they want to discuss' : ''}`],
  )
  if (!open.length)
    return [
      'The user answered these questions but wants to talk them over in the chat before confirming:',
      ...answered,
      'Wait for their message; ask again only what they want to change.',
    ].join('\n')
  return [
    'The user wants to talk about these questions in the chat before answering.',
    ...(answered.length ? ["Answered (use these and don't ask them again):", ...answered] : []),
    'Still open:',
    ...open,
    'Wait for their message, then settle the open questions with them.',
  ].join('\n')
}

/** At this share of the context window, the plan card offers to approve in a
 * fresh session. */
export const FRESH_AT = 0.5

/** The deny message that ends the planning session when its plan is approved
 * in a fresh one; the card shows it as an approval. */
export const FRESH_DENY = 'Approved; the work continues in a fresh session.'

/** The fresh session's first message: the plan, and where to track progress. */
export function freshMessage(plan: string): string {
  const progress = plan.match(/docs\/plans\/[\w.-]+\/progress\.md/)?.[0]
  return `${plan}\n\n---\nThis plan was approved in a new session. Implement it, and keep ${
    progress ?? "the plan's progress.md (docs/plans/<plan-name>/progress.md)"
  } up to date as you go.`
}
