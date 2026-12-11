// The frames agent-host and the controller exchange over the session WebSocket
// (the controller's side is internal/relay/protocol.go, from Phase 2.5). Every
// frame is one JSON text message. The fixtures in testdata/protocol/ are
// decoded by both sides' tests, so a change here that the other side does not
// mirror fails a test.
//
// Frames up that the controller must not miss carry a host-assigned seq,
// increasing for the pod's lifetime. The host keeps them until the controller
// acks them, and after a reconnect resends everything past the welcome's
// `acked`. Token deltas carry no seq: one lost during a reconnect is gone, and
// the complete message follows anyway.
import type { SDKMessage } from '@anthropic-ai/claude-agent-sdk'

/** host → controller, once per connection, before anything else. */
export interface HelloFrame {
  type: 'hello'
  /** The SDK session being resumed, or null on a fresh workspace. */
  resumeId: string | null
  sdkVersion: string
}

/** A complete SDK message, anything but a token delta. */
export interface SdkFrame {
  type: 'sdk'
  seq: number
  message: SDKMessage
}

/** A token delta (an SDK stream_event). Live only: never resent. */
export interface DeltaFrame {
  type: 'delta'
  message: SDKMessage
}

/** host → controller, unsequenced and not stored: the answer to a files
 * request, its result or why there is none. */
export interface FilesResultFrame {
  type: 'files_result'
  id: string
  result?: object | null
  error?: string
}

/** The permission modes the hub offers. */
export type Mode = 'default' | 'acceptEdits' | 'plan' | 'auto'

/** Whether the agent is busy (a turn is running, or tasks are in the
 * background), and the permission mode it is in. */
export interface StateFrame {
  type: 'state'
  seq: number
  turn: 'idle' | 'running' | 'requires_action'
  /** Ids of live background tasks. */
  tasks: string[]
  /** The SDK's permission mode, as it last reported it. */
  mode: string
}

/** The SDK took a queued user message from the input stream. */
export interface DeliveredFrame {
  type: 'delivered'
  seq: number
  messageId: number
}

/** canUseTool is waiting for the user's decision. */
/** A GitHub action a permission card asks the user to approve. Approving
 * the card grants it once at the github-proxy. repo is '' when agent-host
 * could not tell which; target is a ref, an issue or PR number, or '' for
 * any. */
export interface Approval {
  action: 'push' | 'label' | 'close' | 'workflow'
  repo: string
  target: string
  summary: string
}

export interface PermissionRequestFrame {
  type: 'permission_request'
  seq: number
  id: string
  toolName: string
  input: Record<string, unknown>
  title?: string
  reason?: string
  /** The SDK's suggested rules for "don't ask again" (PermissionUpdate[]). */
  suggestions?: unknown[]
  /** GitHub actions approving this card grants (Bash commands only). */
  approvals?: Approval[]
}

/** agent-host's policy refused a tool call before it ran. */
export interface PolicyDeniedFrame {
  type: 'policy_denied'
  seq: number
  toolName: string
  input: Record<string, unknown>
  /** A short stable name for the rule, e.g. gh-pr-merge. */
  rule: string
  /** What the model was told. */
  reason: string
}

/** A handoff card: a step the agent asks the user to take. The tool that
 * raises it returns at once; the answer arrives later as a user message. */
export interface UserActionFrame {
  type: 'user_action'
  seq: number
  id: string
  title: string
  why: string
  /** The branch to run the commands on, '' for none. */
  branch: string
  commands: string[]
  expected: string
  /** merge: an await_merge card, waiting on the pull request from branch in
   * repo. */
  kind: 'action' | 'merge'
  /** A merge card's repo, owner/name; '' otherwise. */
  repo: string
}

/** The thread's repos as checked out in the workspace, and the skills linked
 * from them, after each checkout. */
export interface WorkspaceFrame {
  type: 'workspace'
  seq: number
  /** dir is '' and error says why when a repo could not be checked out. */
  repos: { repo: string; dir: string; error: string }[]
  /** name is what the agent calls the skill: <repo dir>-<skill dir>. */
  skills: { name: string; repo: string; description: string }[]
}

/** The SDK session failed; agent-host exits after sending it. */
export interface ErrorFrame {
  type: 'error'
  seq: number
  message: string
}

export type UpFrame =
  | HelloFrame
  | SdkFrame
  | DeltaFrame
  | FilesResultFrame
  | StateFrame
  | DeliveredFrame
  | PermissionRequestFrame
  | PolicyDeniedFrame
  | UserActionFrame
  | WorkspaceFrame
  | ErrorFrame
export type SequencedUpFrame = Extract<UpFrame, { seq: number }>

/** controller → host, in answer to hello: the highest seq it has already stored. */
export interface WelcomeFrame {
  type: 'welcome'
  acked: number
}

/** Every frame up to seq is stored and need not be resent. */
export interface AckFrame {
  type: 'ack'
  seq: number
}

/** A user message, by its id in the controller's messages table. */
export interface UserFrame {
  type: 'user'
  messageId: number
  text: string
  /** Files sent with the message, fetched from the controller. */
  attachments?: AttachmentRef[]
}

export interface AttachmentRef {
  id: number
  name: string
  mediaType: string
  size: number
}

const isCount = (v: unknown) => Number.isSafeInteger(v) && (v as number) >= 0

const isAttachmentRef = (a: unknown): boolean => {
  const r = a as Record<string, unknown>
  return (
    typeof a === 'object' &&
    a !== null &&
    isCount(r.id) &&
    typeof r.name === 'string' &&
    typeof r.mediaType === 'string' &&
    isCount(r.size)
  )
}

/** Repos (owner/name) to check out into the workspace: before the message
 * that named them, and all of the thread's after each hello. */
export interface CheckoutFrame {
  type: 'checkout'
  repos: string[]
}

export interface InterruptFrame {
  type: 'interrupt'
}

/** Drops the saved session: the next query starts a new one. */
export interface NewSessionFrame {
  type: 'new_session'
}

export interface StopTaskFrame {
  type: 'stop_task'
  taskId: string
}

/** null returns to the default model. */
export interface SetModelFrame {
  type: 'set_model'
  model: string | null
}

export interface SetModeFrame {
  type: 'set_mode'
  mode: Mode
}

export interface PermissionDecisionFrame {
  type: 'permission_decision'
  id: string
  allow: boolean
  /** Told to the model on a deny. */
  message?: string
  /** AskUserQuestion's answers, keyed by question text. Only with allow. */
  answers?: Record<string, string>
  /** The mode to switch to before the tool runs (approving a plan). Only with allow. */
  mode?: Mode
  /** Apply the request's suggested allow rules for the rest of the session. Only with allow. */
  remember?: boolean
}

/** controller → host: a question about the workspace, outside the
 * transcript. fs_list and fs_read take a path relative to the workspace,
 * git_diff a repo's directory. */
export interface FilesFrame {
  type: 'files'
  id: string
  op: 'fs_list' | 'fs_read' | 'git_diff'
  path?: string
  repo?: string
}

export type DownFrame =
  | WelcomeFrame
  | FilesFrame
  | AckFrame
  | UserFrame
  | CheckoutFrame
  | InterruptFrame
  | NewSessionFrame
  | StopTaskFrame
  | SetModelFrame
  | SetModeFrame
  | PermissionDecisionFrame

const modes = new Set(['default', 'acceptEdits', 'plan', 'auto'])

const isRepo = (v: unknown): boolean =>
  typeof v === 'string' &&
  /^[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+$/.test(v) &&
  v.split('/').every((p) => p !== '.' && p !== '..')

const isAnswers = (v: unknown): boolean =>
  typeof v === 'object' &&
  v !== null &&
  !Array.isArray(v) &&
  Object.values(v).every((a) => typeof a === 'string')

/** Parses and checks a frame from the controller, or throws. */
export function parseDown(raw: string): DownFrame {
  const f: unknown = JSON.parse(raw)
  if (typeof f !== 'object' || f === null || !('type' in f)) throw new Error('frame has no type')
  const r = f as Record<string, unknown>
  const isInt = (v: unknown) => Number.isSafeInteger(v) && (v as number) >= 0
  const ok = (() => {
    switch (r.type) {
      case 'welcome':
        return isInt(r.acked)
      case 'ack':
        return isInt(r.seq)
      case 'user':
        return (
          isInt(r.messageId) &&
          typeof r.text === 'string' &&
          (r.attachments === undefined ||
            (Array.isArray(r.attachments) && r.attachments.every(isAttachmentRef)))
        )
      case 'checkout':
        return Array.isArray(r.repos) && r.repos.every(isRepo)
      case 'files':
        return (
          typeof r.id === 'string' &&
          r.id !== '' &&
          ['fs_list', 'fs_read', 'git_diff'].includes(r.op as string) &&
          (r.path === undefined || typeof r.path === 'string') &&
          (r.repo === undefined || typeof r.repo === 'string')
        )
      case 'interrupt':
      case 'new_session':
        return true
      case 'stop_task':
        return typeof r.taskId === 'string'
      case 'set_model':
        return r.model === null || typeof r.model === 'string'
      case 'set_mode':
        return modes.has(r.mode as string)
      case 'permission_decision':
        return (
          typeof r.id === 'string' &&
          typeof r.allow === 'boolean' &&
          (r.message === undefined || typeof r.message === 'string') &&
          (r.answers === undefined || isAnswers(r.answers)) &&
          (r.mode === undefined || modes.has(r.mode as string)) &&
          (r.remember === undefined || typeof r.remember === 'boolean') &&
          (r.allow || (r.answers === undefined && r.mode === undefined && !r.remember))
        )
      default:
        return false
    }
  })()
  if (!ok) throw new Error(`malformed ${String(r.type)} frame`)
  return f as DownFrame
}
