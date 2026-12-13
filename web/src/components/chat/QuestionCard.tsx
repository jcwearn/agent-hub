import { useState } from 'react'
import { ChevronLeft, MessageCircleQuestion } from 'lucide-react'
import { Button } from '@/components/ui/button'
import { cn } from '@/lib/utils'
import { CardFrame, Footer, type Permission } from './PermissionCard'
import { answerText, chatMessage, OTHER, questionsOf, type Answer, type Question } from './cards'
import { useDecision } from './decision'

/** AskUserQuestion, one question at a time as in Claude Code: options (one,
 * or several with multiSelect), an "Other" box, then a summary to submit.
 * "Chat about this" declines so the user can talk it over, handing the agent
 * the answers given so far and the questions still open. */
export function QuestionCard({ threadId, item }: { threadId: number; item: Permission }) {
  const { sending, error, decide } = useDecision(threadId, item.id)
  const questions = questionsOf(item.input)
  const [answers, setAnswers] = useState<Answer[]>(() =>
    questions.map(() => ({ picked: [], other: '' })),
  )
  /** The question shown; questions.length is the summary. */
  const [step, setStep] = useState(0)
  const open = !item.decision && !item.expired
  const single = questions.length === 1
  const complete = questions.length > 0 && answers.every((a) => answerText(a) !== '')

  const submit = () =>
    decide({
      allow: true,
      answers: Object.fromEntries(questions.map((q, i) => [q.question, answerText(answers[i]!)])),
    })
  const chatAbout = () => {
    const given = questions.flatMap((q, i) => {
      const text = answerText(answers[i]!)
      return text ? [[q.question, text] as const] : []
    })
    decide({
      allow: false,
      message: chatMessage(questions, answers, step),
      ...(given.length && { answers: Object.fromEntries(given) }),
    })
  }

  if (!open) {
    const d = item.decision
    return (
      <CardFrame
        label="Question from the agent"
        open={false}
        done={
          <>
            <MessageCircleQuestion className="size-4 shrink-0" aria-hidden />
            {d ? (d.allow ? 'Answered' : 'Discussing in the chat') : 'Question'}
            {d?.by && ` (${d.by})`}
          </>
        }
      >
        <dl className="space-y-2">
          {questions.map((q) => (
            <div key={q.question}>
              <dt className="text-muted-foreground">{q.question}</dt>
              {d?.answers?.[q.question] ? (
                <dd>→ {d.answers[q.question]}</dd>
              ) : (
                d && !d.allow && <dd className="text-muted-foreground">→ in the chat</dd>
              )}
            </div>
          ))}
        </dl>
        <Footer expired={item.expired} error={error} />
      </CardFrame>
    )
  }

  const onSummary = step >= questions.length
  const pick = (qi: number, value: string, multi: boolean) => {
    setAnswers((all) =>
      all.map((a, i) => {
        if (i !== qi) return a
        if (!multi) return { ...a, picked: [value] }
        const has = a.picked.includes(value)
        return { ...a, picked: has ? a.picked.filter((p) => p !== value) : [...a.picked, value] }
      }),
    )
    // A single choice answers the question: on to the next.
    if (!multi && value !== OTHER && !single) setStep(qi + 1)
  }
  const setOther = (qi: number, text: string) =>
    setAnswers((all) => all.map((a, i) => (i === qi ? { ...a, other: text } : a)))

  return (
    <CardFrame label="Question from the agent" open>
      <div className="flex items-center gap-2 font-medium">
        <MessageCircleQuestion className="size-4 shrink-0" aria-hidden />
        <span className="flex-1">
          {single
            ? 'The agent has a question'
            : onSummary
              ? 'Your answers'
              : `Question ${step + 1} of ${questions.length}`}
        </span>
        {!single && (
          <span className="flex gap-1" aria-hidden>
            {questions.map((q, i) => (
              <span
                key={q.question}
                className={cn(
                  'size-1.5 rounded-full',
                  i === step
                    ? 'bg-foreground'
                    : answerText(answers[i]!)
                      ? 'bg-foreground/50'
                      : 'bg-muted-foreground/30',
                )}
              />
            ))}
          </span>
        )}
      </div>

      {onSummary ? (
        <ol className="mt-3 space-y-1" aria-label="Your answers">
          {questions.map((q, i) => (
            <li key={q.question}>
              <button
                type="button"
                className="w-full rounded px-2 py-1.5 text-left hover:bg-muted/50"
                aria-label={`Change the answer to: ${q.question}`}
                onClick={() => setStep(i)}
              >
                <span className="block text-xs text-muted-foreground">{q.question}</span>
                <span className="block">{answerText(answers[i]!) || '—'}</span>
              </button>
            </li>
          ))}
        </ol>
      ) : (
        <QuestionStep
          key={step}
          name={`${item.id}-${step}`}
          question={questions[step]!}
          answer={answers[step]!}
          disabled={sending}
          onPick={(value) => pick(step, value, questions[step]!.multiSelect === true)}
          onOther={(text) => setOther(step, text)}
        />
      )}

      <div className="mt-3 flex flex-wrap items-center gap-2">
        {step > 0 && (
          <Button size="sm" variant="ghost" disabled={sending} onClick={() => setStep(step - 1)}>
            <ChevronLeft />
            Back
          </Button>
        )}
        {single || onSummary ? (
          <Button size="sm" disabled={sending || !complete} onClick={submit}>
            Submit
          </Button>
        ) : (
          <Button
            size="sm"
            disabled={sending || answerText(answers[step]!) === ''}
            onClick={() => setStep(step + 1)}
          >
            Next
          </Button>
        )}
        <Button
          size="sm"
          variant="outline"
          className="ml-auto"
          disabled={sending}
          onClick={chatAbout}
        >
          {onSummary ? 'Chat about these' : 'Chat about this'}
        </Button>
      </div>
      <Footer expired={item.expired} error={error} />
    </CardFrame>
  )
}

/** One question's options, an "Other" box, and the picked option's preview. */
function QuestionStep({
  name,
  question: q,
  answer: a,
  disabled,
  onPick,
  onOther,
}: {
  name: string
  question: Question
  answer: Answer
  disabled: boolean
  onPick: (value: string) => void
  onOther: (text: string) => void
}) {
  const type = q.multiSelect ? 'checkbox' : 'radio'
  const shownPreview = q.options.find((o) => a.picked.includes(o.label) && o.preview)?.preview
  return (
    <fieldset className="mt-3" disabled={disabled}>
      <legend className="text-sm">
        {q.header && (
          <span className="mr-2 rounded bg-muted px-1.5 py-0.5 text-xs text-muted-foreground">
            {q.header}
          </span>
        )}
        {q.question}
        {q.multiSelect && <span className="ml-1 text-xs text-muted-foreground">(pick any)</span>}
      </legend>
      <div className="mt-2 flex flex-col gap-1">
        {q.options.map((o) => (
          <label
            key={o.label}
            className="flex min-h-10 cursor-pointer items-start gap-2 rounded px-2 py-1.5 hover:bg-muted/50"
          >
            <input
              type={type}
              name={name}
              className="mt-1"
              checked={a.picked.includes(o.label)}
              onChange={() => onPick(o.label)}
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
            type={type}
            name={name}
            className="mt-2"
            aria-label="Other"
            checked={a.picked.includes(OTHER)}
            onChange={() => onPick(OTHER)}
          />
          <input
            type="text"
            aria-label={`Other answer to: ${q.question}`}
            placeholder="Other…"
            className="h-8 flex-1 rounded-md border border-input bg-background px-2 text-base md:text-sm"
            value={a.other}
            onFocus={() => !a.picked.includes(OTHER) && onPick(OTHER)}
            onChange={(e) => onOther(e.target.value)}
          />
        </label>
        {shownPreview && (
          <pre className="mt-1 max-h-60 overflow-auto rounded bg-muted/50 p-2 font-mono text-xs whitespace-pre-wrap">
            {shownPreview}
          </pre>
        )}
      </div>
    </fieldset>
  )
}
