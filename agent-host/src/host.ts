// One Claude Agent SDK session in streaming-input mode, driven by frames from
// the controller. The SDK's `query` is passed in, so tests run against a fake.
import { randomUUID } from 'node:crypto'
import type {
  HookCallback,
  Options,
  PermissionMode,
  PermissionResult,
  PermissionUpdate,
  Query,
  SDKMessage,
  SDKUserMessage,
  query,
} from '@anthropic-ai/claude-agent-sdk'
import { checkCommand, managedSettings } from './policy.ts'
import type { DownFrame, PermissionDecisionFrame, StateFrame } from './protocol.ts'
import type { Outgoing } from './relay.ts'

export interface HostOptions {
  query: typeof query
  /** Base options; the host adds the prompt stream, resume, canUseTool and
   * agent-hub's policy (managedSettings and a PreToolUse hook). */
  options: Options
  /** The SDK session to resume, if the workspace has one. */
  resume?: string
  send: (frame: Outgoing) => void
  /** Called with the session id from each init, to persist it for resume. */
  saveSessionId: (id: string) => void
  log?: (msg: string) => void
}

interface Queued {
  messageId: number
  text: string
}

type Decision = Pick<PermissionDecisionFrame, 'allow' | 'message' | 'answers' | 'mode' | 'remember'>

/** The suggestions "don't ask again" applies: allow rules only, and only for
 * this session. Settings files are not written, and suggestions that would
 * change the mode or add directories are left out. */
export function rememberable(suggestions: PermissionUpdate[] | undefined): PermissionUpdate[] {
  return (suggestions ?? []).flatMap((s): PermissionUpdate[] =>
    (s.type === 'addRules' || s.type === 'replaceRules') && s.behavior === 'allow'
      ? [{ type: 'addRules', rules: s.rules, behavior: 'allow', destination: 'session' }]
      : [],
  )
}

export class Host {
  #opts: HostOptions
  #log: (msg: string) => void
  #q: Query | null = null
  #queue: Queued[] = []
  /** Every message id ever queued: the controller resends what is still
   * queued on each reconnect, and a message must reach the SDK once. */
  #seen = new Set<number>()
  #wake: (() => void) | null = null
  #approvals = new Map<string, (d: Decision) => void>()
  #turn: StateFrame['turn'] = 'idle'
  #tasks: string[] = []
  #mode: string
  /** Once the SDK reports its own state, the host stops inferring it. */
  #sdkReportsState = false

  constructor(opts: HostOptions) {
    this.#opts = opts
    this.#log = opts.log ?? ((msg) => console.error(`host: ${msg}`))
    this.#mode = opts.options.permissionMode ?? 'default'
  }

  /** Runs the session until the SDK's stream ends, which only a failure causes. */
  async run(): Promise<void> {
    this.#q = this.#opts.query({
      prompt: this.#input(),
      options: {
        ...this.#opts.options,
        resume: this.#opts.resume,
        canUseTool: (name, input, o) => this.#canUseTool(name, input, o),
        managedSettings,
        hooks: {
          ...this.#opts.options.hooks,
          PreToolUse: [
            ...(this.#opts.options.hooks?.PreToolUse ?? []),
            { matcher: 'Bash', hooks: [this.#checkBash] },
          ],
        },
      },
    })
    for await (const msg of this.#q) this.#forward(msg)
  }

  /** Acts on a frame from the controller. */
  async handle(frame: DownFrame): Promise<void> {
    switch (frame.type) {
      case 'user':
        if (this.#seen.has(frame.messageId)) return
        this.#seen.add(frame.messageId)
        this.#queue.push({ messageId: frame.messageId, text: frame.text })
        this.#wake?.()
        return
      case 'permission_decision': {
        const resolve = this.#approvals.get(frame.id)
        if (!resolve) {
          this.#log(`decision for unknown permission request ${frame.id}`)
          return
        }
        resolve(frame)
        return
      }
    }
    const q = this.#q
    if (!q) return
    try {
      switch (frame.type) {
        case 'interrupt':
          await q.interrupt()
          return
        case 'stop_task':
          await q.stopTask(frame.taskId)
          return
        case 'set_model':
          await q.setModel(frame.model ?? undefined)
          return
        case 'set_mode':
          await q.setPermissionMode(frame.mode as PermissionMode)
          this.#setMode(frame.mode)
          return
      }
    } catch (err) {
      this.#log(`${frame.type}: ${String(err)}`)
    }
  }

  /** The prompt stream: a message counts as delivered when the SDK pulls it. */
  async *#input(): AsyncGenerator<SDKUserMessage> {
    for (;;) {
      const next = this.#queue.shift()
      if (!next) {
        await new Promise<void>((resolve) => (this.#wake = resolve))
        this.#wake = null
        continue
      }
      this.#opts.send({ type: 'delivered', messageId: next.messageId })
      if (!this.#sdkReportsState) this.#setState('running', this.#tasks, this.#mode)
      yield {
        type: 'user',
        message: { role: 'user', content: next.text },
        parent_tool_use_id: null,
      }
    }
  }

  #forward(msg: SDKMessage): void {
    if (msg.type === 'stream_event') {
      this.#opts.send({ type: 'delta', message: msg })
      return
    }
    this.#opts.send({ type: 'sdk', message: msg })
    if (msg.type === 'system') {
      switch (msg.subtype) {
        case 'init':
          this.#opts.saveSessionId(msg.session_id)
          this.#setMode(msg.permissionMode)
          break
        case 'status':
          if (msg.permissionMode) this.#setMode(msg.permissionMode)
          break
        case 'session_state_changed':
          this.#sdkReportsState = true
          this.#setState(msg.state, this.#tasks, this.#mode)
          break
        case 'background_tasks_changed':
          this.#setState(
            this.#turn,
            msg.tasks.filter((t) => !t.ambient).map((t) => t.task_id),
            this.#mode,
          )
          break
      }
    } else if (msg.type === 'result' && !this.#sdkReportsState) {
      this.#setState('idle', this.#tasks, this.#mode)
    }
  }

  #setMode(mode: string | undefined): void {
    if (mode) this.#setState(this.#turn, this.#tasks, mode)
  }

  #setState(turn: StateFrame['turn'], tasks: string[], mode: string): void {
    if (
      turn === this.#turn &&
      mode === this.#mode &&
      tasks.length === this.#tasks.length &&
      tasks.every((t, i) => t === this.#tasks[i])
    )
      return
    this.#turn = turn
    this.#tasks = tasks
    this.#mode = mode
    this.#opts.send({ type: 'state', turn, tasks, mode })
  }

  /** Refuses Bash commands agent-hub never allows, telling the model why and
   * the controller what, for the audit log and the transcript. */
  #checkBash: HookCallback = async (input) => {
    if (input.hook_event_name !== 'PreToolUse') return {}
    const toolInput = (input.tool_input ?? {}) as Record<string, unknown>
    const command = typeof toolInput.command === 'string' ? toolInput.command : ''
    const v = checkCommand(command)
    if (!v) return {}
    this.#opts.send({
      type: 'policy_denied',
      toolName: input.tool_name,
      input: toolInput,
      rule: v.rule,
      reason: v.reason,
    })
    return {
      hookSpecificOutput: {
        hookEventName: 'PreToolUse',
        permissionDecision: 'deny',
        permissionDecisionReason: v.reason,
      },
    }
  }

  async #canUseTool(
    toolName: string,
    input: Record<string, unknown>,
    opts: {
      signal: AbortSignal
      title?: string
      decisionReason?: string
      suggestions?: PermissionUpdate[]
    },
  ): Promise<PermissionResult> {
    const id = randomUUID()
    const suggestions = opts.suggestions?.length ? opts.suggestions : undefined
    const decision = await new Promise<Decision>((resolve) => {
      this.#approvals.set(id, resolve)
      opts.signal.addEventListener(
        'abort',
        () => resolve({ allow: false, message: 'The request was cancelled.' }),
        { once: true },
      )
      this.#opts.send({
        type: 'permission_request',
        id,
        toolName,
        input,
        title: opts.title,
        reason: opts.decisionReason,
        suggestions,
      })
    })
    this.#approvals.delete(id)
    if (!decision.allow)
      return { behavior: 'deny', message: decision.message || 'Denied by the user.' }
    // Approving a plan switches the mode before the session goes on, as
    // Claude Code does.
    if (decision.mode && this.#q) {
      try {
        await this.#q.setPermissionMode(decision.mode as PermissionMode)
        this.#setMode(decision.mode)
      } catch (err) {
        this.#log(`set mode ${decision.mode}: ${String(err)}`)
      }
    }
    const result: PermissionResult = {
      behavior: 'allow',
      updatedInput: decision.answers ? { ...input, answers: decision.answers } : input,
    }
    const rules = decision.remember ? rememberable(suggestions) : []
    if (rules.length) result.updatedPermissions = rules
    return result
  }
}
