import { useState } from 'react'
import { MessageCircleQuestion } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { CardFrame, Decided, Footer, type Permission } from './PermissionCard'
import { answerText, OTHER, questionsOf, type Answer } from './cards'
import { useDecision } from './decision'

/** AskUserQuestion: options per question (one, or several with
 * multiSelect), an "Other" box, and "reply in chat instead", which declines
 * so the user can answer in their own words. */
export function QuestionCard({ threadId, item }: { threadId: number; item: Permission }) {
  const { sending, error, decide } = useDecision(threadId, item.id)
  const questions = questionsOf(item.input)
  const [answers, setAnswers] = useState<Answer[]>(() =>
    questions.map(() => ({ picked: [], other: '' })),
  )
  const open = !item.decision && !item.expired
  const complete = questions.length > 0 && answers.every((a) => answerText(a) !== '')

  const pick = (qi: number, value: string, multi: boolean) =>
    setAnswers((all) =>
      all.map((a, i) => {
        if (i !== qi) return a
        if (!multi) return { ...a, picked: [value] }
        const has = a.picked.includes(value)
        return { ...a, picked: has ? a.picked.filter((p) => p !== value) : [...a.picked, value] }
      }),
    )
  const setOther = (qi: number, text: string) =>
    setAnswers((all) => all.map((a, i) => (i === qi ? { ...a, other: text } : a)))

  const submit = () =>
    decide({
      allow: true,
      answers: Object.fromEntries(questions.map((q, i) => [q.question, answerText(answers[i]!)])),
    })

  return (
    <CardFrame label="Question from the agent" open={open}>
      <div className="flex items-center gap-2 font-medium">
        <MessageCircleQuestion className="size-4 shrink-0" aria-hidden />
        {questions.length === 1 ? 'The agent has a question' : 'The agent has questions'}
      </div>
      {questions.map((q, qi) => {
        const a = answers[qi]!
        const shownPreview = q.options.find((o) => a.picked.includes(o.label) && o.preview)?.preview
        const decided = item.decision?.answers?.[q.question]
        return (
          <fieldset key={q.question} className="mt-3" disabled={!open || sending}>
            <legend className="text-sm">
              {q.header && (
                <span className="mr-2 rounded bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">
                  {q.header}
                </span>
              )}
              {q.question}
            </legend>
            {open ? (
              <div className="mt-2 flex flex-col gap-1">
                {q.options.map((o) => (
                  <label
                    key={o.label}
                    className="flex cursor-pointer items-start gap-2 rounded px-2 py-1.5 hover:bg-muted/50"
                  >
                    <input
                      type={q.multiSelect ? 'checkbox' : 'radio'}
                      name={`${item.id}-${qi}`}
                      className="mt-1"
                      checked={a.picked.includes(o.label)}
                      onChange={() => pick(qi, o.label, q.multiSelect === true)}
                    />
                    <span>
                      <span className="font-medium">{o.label}</span>
                      {o.description && (
                        <span className="block text-xs text-muted-foreground">{o.description}</span>
                      )}
                    </span>
                  </label>
                ))}
                <label className="flex items-start gap-2 rounded px-2 py-1.5">
                  <input
                    type={q.multiSelect ? 'checkbox' : 'radio'}
                    name={`${item.id}-${qi}`}
                    className="mt-2"
                    aria-label="Other"
                    checked={a.picked.includes(OTHER)}
                    onChange={() => pick(qi, OTHER, q.multiSelect === true)}
                  />
                  <input
                    type="text"
                    aria-label={`Other answer to: ${q.question}`}
                    placeholder="Other…"
                    className="h-8 flex-1 rounded-md border border-input bg-background px-2 text-base md:text-sm"
                    value={a.other}
                    onFocus={() =>
                      !a.picked.includes(OTHER) && pick(qi, OTHER, q.multiSelect === true)
                    }
                    onChange={(e) => setOther(qi, e.target.value)}
                  />
                </label>
                {shownPreview && (
                  <pre className="mt-1 max-h-60 overflow-auto rounded bg-muted/50 p-2 font-mono text-xs whitespace-pre-wrap">
                    {shownPreview}
                  </pre>
                )}
              </div>
            ) : (
              decided && <p className="mt-1 text-xs">→ {decided}</p>
            )}
          </fieldset>
        )
      })}
      {open && (
        <div className="mt-3 flex flex-wrap gap-2">
          <Button size="sm" disabled={sending || !complete} onClick={submit}>
            Submit
          </Button>
          <Button
            size="sm"
            variant="outline"
            disabled={sending}
            onClick={() =>
              decide({
                allow: false,
                message: 'The user chose to answer in the chat instead. Wait for their message.',
              })
            }
          >
            Reply in chat instead
          </Button>
        </div>
      )}
      {item.decision && (
        <Decided>
          {item.decision.allow ? 'Answered' : 'Answering in the chat instead'}
          {item.decision.by && ` (${item.decision.by})`}
        </Decided>
      )}
      <Footer expired={item.expired} error={error} />
    </CardFrame>
  )
}
