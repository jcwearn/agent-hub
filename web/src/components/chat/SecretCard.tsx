import { useEffect, useState } from 'react'
import { Check, Copy, ExternalLink, KeyRound } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  answerSecret,
  defaultVaultUrl,
  getVaultUrl,
  type SecretBody,
  type SecretReason,
} from '@/lib/api'
import { secretOpen, type Item, type SecretKey } from '@/lib/transcript'
import { CardFrame, Decided, Footer } from './PermissionCard'

type Secret = Extract<Item, { kind: 'secret' }>

/** Makes a random value and puts it on the clipboard, never on screen. A
 * constant: nothing the agent sends decides what the user runs. */
export const generateCommand = "openssl rand -hex 32 | tr -d '\\n' | pbcopy"

const declineReasons: Record<SecretReason, string> = {
  wrong_keys: 'Wrong keys',
  not_now: 'Not now',
  use_handoff: 'Use a handoff instead',
  other: 'Other',
}

/** Longest a reason is shown. */
const maxReason = 200

const hex = (c: string) => `\\u{${c.codePointAt(0)!.toString(16)}}`

/** s with every character outside printable ASCII shown as an escape, so a
 * branch or reason cannot hide text or pass for another. */
function visible(s: string): string {
  return s.replace(/[^\x20-\x7e]/gu, hex)
}

/** The agent's words, with control and format characters (bidi among them)
 * shown as escapes. Other text is kept: it is labelled as the agent's. */
function agentText(s: string): string {
  return s.replace(/[\p{Cc}\p{Cf}]/gu, hex)
}

function reasonText(r: string): string {
  const v = visible(r)
  return v.length > maxReason ? `${v.slice(0, maxReason - 1)}…` : v
}

/** A secret card: the agent asks the user to create Bitwarden values for an
 * ExternalSecret on its branch. The values never pass through agent-hub, so
 * the card has buttons and copy buttons only, and no field to type into. The
 * answer comes back on the event stream, which moves the card on. */
export function SecretCard({ threadId, item }: { threadId: number; item: Secret }) {
  const [sending, setSending] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [declining, setDeclining] = useState(false)
  const [vault, setVault] = useState(defaultVaultUrl)
  const open = secretOpen(item.status)
  const approval = item.status === 'needs_approval'
  const names = item.names.map(visible).join(', ')

  useEffect(() => {
    if (item.status !== 'pending') return
    let live = true
    void getVaultUrl().then((v) => live && setVault(v))
    return () => {
      live = false
    }
  }, [item.status])

  const answer = async (body: SecretBody) => {
    setSending(true)
    setError(null)
    try {
      await answerSecret(threadId, item.id, body)
      setDeclining(false)
    } catch (err) {
      setError(visible(err instanceof Error ? err.message : String(err)))
    } finally {
      // Approve leaves the card open, at the secret stage.
      setSending(false)
    }
  }

  const reason = item.reason
    ? (declineReasons[item.reason as SecretReason] ?? 'no reason')
    : 'no reason'
  const done =
    item.status === 'created'
      ? `Created: ${names}`
      : item.status === 'declined'
        ? `Declined (${reason}): ${names}`
        : open
          ? undefined
          : `No longer waiting: ${names}`
  const asked = [...item.keys].sort((a, b) => Number(a.class === 'own') - Number(b.class === 'own'))

  return (
    <CardFrame
      label={`Secret request: ${names}`}
      open={open}
      done={
        done && (
          <>
            <KeyRound className="size-4 shrink-0" aria-hidden />
            <span className="truncate">{done}</span>
          </>
        )
      }
    >
      <div className="flex items-center gap-2 font-medium">
        <KeyRound className="size-4 shrink-0" aria-hidden />
        {approval ? 'Approve a secret request' : 'Create secrets in Bitwarden'}
      </div>
      <dl className="mt-1 grid grid-cols-[auto_1fr] gap-x-2 text-xs">
        <dt className="text-muted-foreground">Repo</dt>
        <dd className="font-mono break-all">{visible(item.repo)}</dd>
        <dt className="text-muted-foreground">Branch</dt>
        <dd className="font-mono break-all">{visible(item.branch)}</dd>
        <dt className="text-muted-foreground">File</dt>
        <dd className="font-mono break-all">{visible(item.path)}</dd>
        <dt className="text-muted-foreground">Secret</dt>
        <dd className="font-mono break-all">
          {visible(item.namespace)}/{names}
        </dd>
      </dl>

      {approval ? (
        <ApprovalKeys keys={asked} />
      ) : (
        <ul aria-label="Keys" className="mt-3 space-y-3">
          {item.keys.map((k) => (
            <KeyEntry key={k.name} k={k} withCommand={open} />
          ))}
        </ul>
      )}

      {item.status === 'pending' && (
        <>
          <a
            href={vault}
            target="_blank"
            rel="noopener noreferrer"
            className="mt-3 inline-flex items-center gap-1 text-xs underline underline-offset-2"
          >
            Open Bitwarden <ExternalLink className="size-3" aria-hidden />
          </a>
          <p className="mt-2 text-xs text-muted-foreground">
            Use only this card&apos;s buttons and link. Values go into Bitwarden only. agent-hub
            never asks for one, so don&apos;t paste a value into this chat or any card.
          </p>
        </>
      )}

      {open && !declining && (
        <div className="mt-3 flex flex-wrap gap-2">
          {approval ? (
            <Button
              size="sm"
              disabled={sending}
              onClick={() => void answer({ response: 'approve' })}
            >
              Approve
            </Button>
          ) : (
            <Button
              size="sm"
              disabled={sending}
              onClick={() => void answer({ response: 'created' })}
            >
              Created
            </Button>
          )}
          <Button size="sm" variant="outline" disabled={sending} onClick={() => setDeclining(true)}>
            Decline
          </Button>
        </div>
      )}
      {open && declining && (
        <div className="mt-3">
          <p className="text-xs text-muted-foreground">Why not?</p>
          <div role="group" aria-label="Decline reason" className="mt-1 flex flex-wrap gap-2">
            {(Object.keys(declineReasons) as SecretReason[]).map((r) => (
              <Button
                key={r}
                size="sm"
                variant="outline"
                disabled={sending}
                onClick={() => void answer({ response: 'declined', reason: r })}
              >
                {declineReasons[r]}
              </Button>
            ))}
            <Button
              size="sm"
              variant="ghost"
              disabled={sending}
              onClick={() => setDeclining(false)}
            >
              Back
            </Button>
          </div>
        </div>
      )}

      {(item.approvedBy || item.decidedBy) && (
        <Decided>
          {[
            item.approvedBy && `Approved by ${item.approvedBy}`,
            item.status === 'created' && `Created${item.decidedBy ? ` by ${item.decidedBy}` : ''}`,
            item.status === 'declined' &&
              `Declined${item.decidedBy ? ` by ${item.decidedBy}` : ''}: ${reason}`,
          ]
            .filter(Boolean)
            .join(' · ')}
        </Decided>
      )}
      <Footer error={error} />
    </CardFrame>
  )
}

function ApprovalKeys({ keys }: { keys: SecretKey[] }) {
  const risky = keys.filter((k) => k.class !== 'own')
  const own = keys.filter((k) => k.class === 'own')
  return (
    <>
      <p className="mt-3 text-xs text-muted-foreground">
        {risky.length === 1 ? 'This key needs' : 'These keys need'} your approval before the values
        are created:
      </p>
      <ul aria-label="Keys to approve" className="mt-1 space-y-2">
        {risky.map((k) => (
          <li key={k.name}>
            <span className="font-mono break-all">{visible(k.name)}</span>
            <ul className="mt-0.5 list-disc pl-5 font-mono text-xs break-all">
              {k.reasons.map((r, i) => (
                <li key={i}>{reasonText(r)}</li>
              ))}
            </ul>
            <AgentSays text={k.description} />
          </li>
        ))}
      </ul>
      {own.length > 0 && (
        <>
          <p className="mt-3 text-xs text-muted-foreground">No approval needed:</p>
          <ul aria-label="Other keys" className="mt-1 space-y-1">
            {own.map((k) => (
              <li key={k.name} className="font-mono break-all">
                {visible(k.name)}
              </li>
            ))}
          </ul>
        </>
      )}
    </>
  )
}

function KeyEntry({ k, withCommand }: { k: SecretKey; withCommand: boolean }) {
  const random = k.kind === 'random'
  return (
    <li>
      <div className="flex items-center gap-1">
        <span className="min-w-0 font-mono break-all">{visible(k.name)}</span>
        <CopyButton text={k.name} label={`Copy ${visible(k.name)}`} />
      </div>
      <p className="text-xs text-muted-foreground">
        Store <span className="font-mono">{visible(k.store)}</span>
        {' · '}
        {random ? 'a new random value' : 'a value you have'}
      </p>
      <AgentSays text={k.description} />
      {withCommand && random && k.class === 'own' && (
        <div className="mt-1 flex items-center gap-1">
          <code className="min-w-0 rounded bg-muted/50 px-1.5 py-0.5 text-xs break-all">
            {generateCommand}
          </code>
          <CopyButton text={generateCommand} label="Copy the command" />
        </div>
      )}
      {withCommand && random && k.class !== 'own' && (
        <p className="mt-1 text-xs text-attention">
          The agent asked for a new random value. Generate one only if this key is new; it may
          already hold a live credential.
        </p>
      )}
    </li>
  )
}

function AgentSays({ text }: { text: string }) {
  if (!text) return null
  return (
    <p className="mt-0.5 text-xs text-muted-foreground italic break-words">
      The agent says: &ldquo;<bdi>{agentText(text)}</bdi>&rdquo;
    </p>
  )
}

function CopyButton({ text, label }: { text: string; label: string }) {
  const [copied, setCopied] = useState(false)
  const [failed, setFailed] = useState(false)
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text)
      setCopied(true)
      setTimeout(() => setCopied(false), 2000)
    } catch {
      setFailed(true)
    }
  }
  return (
    <Button
      size="icon"
      variant="ghost"
      className="size-7 shrink-0"
      aria-label={copied ? 'Copied' : failed ? `${label} (failed; select it instead)` : label}
      onClick={() => void copy()}
    >
      {copied ? <Check className="size-4" /> : <Copy className="size-4" />}
    </Button>
  )
}
