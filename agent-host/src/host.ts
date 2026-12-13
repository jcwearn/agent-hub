// One Claude Agent SDK session in streaming-input mode, driven by frames from
// the controller. The SDK's `query` is passed in, so tests run against a fake.
import { execFile } from 'node:child_process'
import { randomUUID } from 'node:crypto'
import { resolve as resolvePath } from 'node:path'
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
import {
  type ApprovalAsk,
  type Violation,
  checkCommand,
  classifyApproval,
  managedSettings,
} from './policy.ts'
import type {
  Approval,
  AttachmentRef,
  DownFrame,
  FilesFrame,
  PermissionDecisionFrame,
  StateFrame,
} from './protocol.ts'
import type { Outgoing } from './relay.ts'
import type { Checkout } from './workspace.ts'

/** Settings every session runs with. Compact well before the model's window
 * fills, keep long Bash output (default 30000 chars) in a file with a preview
 * instead of in context, and add no Claude attribution to commits or PRs. */
export const sessionSettings = {
  autoCompactWindow: 200_000,
  bashOutputMaxChars: 12_000,
  attribution: { commit: '', pr: '', sessionUrl: false },
} satisfies Options['settings']

export interface HostOptions {
  query: typeof query
  /** Base options; the host adds the prompt stream, resume, canUseTool and
   * agent-hub's policy (managedSettings and a PreToolUse hook). */
  options: Options
  /** The SDK session to resume, if the workspace has one. */
  resume?: string
  /** In-process MCP servers, made afresh for each query: one instance
   * cannot serve two. */
  mcpServers?: () => NonNullable<Options['mcpServers']>
  /** Builds a message's content with its attachments; without it they are
   * left out. */
  content?: (messageId: number, text: string, refs: AttachmentRef[]) => Promise<Content>
  /** Answers the UI's questions about the workspace; without it they get
   * an error. */
  files?: { answer(f: FilesFrame): Promise<{ result: object } | { error: string }> }
  /** Checks out the thread's repos; without it checkout frames are ignored. */
  workspace?: { checkout(repos: string[]): Promise<Checkout> }
  send: (frame: Outgoing) => void
  /** Called with the session id from each init, to persist it for resume. */
  saveSessionId: (id: string) => void
  /** Forgets the saved session, so a restart of the pod starts a new one. */
  clearSessionId?: () => void
  /** For a new session: the directory to start in, given the checked-out
   * repos' directories once the first message has arrived. Without it, or
   * when resuming, the session starts in options.cwd. */
  startIn?: (repoDirs: string[]) => string
  /** Runs a read-only git command in dir and returns its trimmed output,
   * or null if it fails. Defaults to the git binary; tests pass a fake. */
  git?: Git
  log?: (msg: string) => void
}

export type Git = (args: string[], dir: string) => Promise<string | null>

const runGit: Git = (args, dir) =>
  new Promise((done) =>
    execFile('git', args, { cwd: dir, timeout: 10000 }, (err, out) =>
      done(err ? null : String(out).trim()),
    ),
  )

/** owner/name from a GitHub remote URL (https, http, ssh or scp form). */
export function repoFromURL(url: string): string {
  const m = /github\.com[/:]([A-Za-z0-9._-]+)\/([A-Za-z0-9._-]+?)(?:\.git)?\/?$/.exec(url)
  return m ? `${m[1]}/${m[2]}` : ''
}

/** What the hook does with a command that acts on GitHub: the approvals its
 * card asks for, or the reason it is refused outright. */
export interface Resolved {
  approvals: Approval[]
  refused?: Violation
}

/** Completes what the command line left out of each ask from git, in the
 * directory the command runs in: the repo from the remote, and the branch a
 * bare `git push` goes to. A push to an agent/* branch needs no approval and
 * is dropped. A push that would create a branch outside agent/ is refused:
 * the github-proxy never lets one through, so a card would promise what an
 * approval cannot give. */
export async function resolveApprovals(
  asks: ApprovalAsk[],
  cwd: string,
  git: Git,
): Promise<Resolved> {
  const out: Approval[] = []
  const origin = async (dir: string, remote = 'origin') =>
    repoFromURL((await git(['remote', 'get-url', remote], dir)) ?? '')
  for (const a of asks) {
    const dir = a.dir ? resolvePath(cwd, a.dir) : cwd
    if (a.action !== 'push') {
      const repo = a.repo ?? (await origin(dir))
      out.push(approval(a.action, repo, a.target))
      continue
    }
    let branch = a.target
    let remote = a.remote ?? ''
    if (branch === '' || branch === 'HEAD') {
      // Where a bare push goes: the push destination git would use, or the
      // current branch (push.default simple).
      const dest =
        branch === '' ? ((await git(['rev-parse', '--abbrev-ref', '@{push}'], dir)) ?? '') : ''
      const slash = dest.indexOf('/')
      if (slash > 0) {
        remote ||= dest.slice(0, slash)
        branch = dest.slice(slash + 1)
      } else {
        branch = (await git(['branch', '--show-current'], dir)) ?? ''
      }
    }
    if (branch.startsWith('agent/')) continue
    const repo = repoFromURL(remote) || (await origin(dir, remote || 'origin'))
    if (branch) {
      // '' is a definite "no such branch"; null (git failed) leaves it to
      // the card and the proxy.
      const found = await git(
        ['ls-remote', '--heads', remote || 'origin', `refs/heads/${branch}`],
        dir,
      )
      if (found === '')
        return {
          approvals: [],
          refused: {
            rule: 'git-push-new-branch',
            reason:
              `agent-hub policy: agents create branches only under agent/. ${branch} does not exist` +
              `${repo ? ` in ${repo}` : ''}, so this push would create it. Push to an agent/ branch ` +
              'instead, or ask the user to create the branch first.',
          },
        }
    }
    out.push(approval('push', repo, branch))
  }
  return { approvals: out }
}

function approval(action: ApprovalAsk['action'], repo: string, target: string): Approval {
  const where = repo ? ` in ${repo}` : ''
  let summary: string
  switch (action) {
    case 'push':
      summary = target ? `push to ${target}${where}` : `push to a branch${where}`
      target = target ? `refs/heads/${target}` : ''
      break
    case 'label':
      summary = target ? `change labels on #${target}${where}` : `set labels${where}`
      break
    case 'close':
      summary = target ? `close #${target}${where}` : `close an issue or PR${where}`
      break
    case 'workflow':
      summary = target ? `run the ${target} workflow${where}` : `run a workflow${where}`
      target = ''
      break
  }
  if (!repo) summary += ' (agent-hub could not tell which repo, so GitHub may refuse it)'
  return { action, repo: repo.toLowerCase(), target, summary }
}

type Content = SDKUserMessage['message']['content']

interface Queued {
  messageId: number
  text: string
  attachments: AttachmentRef[]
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
  /** While above zero the prompt stream hands the SDK nothing: a checkout
   * or a restart is under way. */
  #holds = 0
  /** Which query's prompt stream is current; an older one stops. */
  #gen = 0
  #sessionId: string | undefined
  /** The generated CLAUDE.md changed: restart the query once it is idle. */
  #restartPending = false
  #restarting = false
  /** Every message id ever queued: the controller resends what is still
   * queued on each reconnect, and a message must reach the SDK once. */
  #seen = new Set<number>()
  #wake: (() => void) | null = null
  #approvals = new Map<string, (d: Decision) => void>()
  /** GitHub actions the PreToolUse hook found in a tool call, for its card. */
  #asks = new Map<string, Approval[]>()
  #git: Git
  #turn: StateFrame['turn'] = 'idle'
  #tasks: string[] = []
  #mode: string
  /** Once the SDK reports its own state, the host stops inferring it. */
  #sdkReportsState = false
  /** The checked-out repos' directories, from the latest checkout. */
  #repoDirs: string[] = []
  #cwd: string | undefined
  /** A model chosen before the first query exists. */
  #model: string | undefined

  constructor(opts: HostOptions) {
    this.#opts = opts
    this.#log = opts.log ?? ((msg) => console.error(`host: ${msg}`))
    this.#mode = opts.options.permissionMode ?? 'default'
    this.#git = opts.git ?? runGit
    this.#sessionId = opts.resume
  }

  /** Runs the session until the SDK's stream ends, which only a failure
   * causes. A restart (after the workspace's CLAUDE.md changed) resumes the
   * same session in a new query, keeping the queued messages. */
  async run(): Promise<void> {
    this.#cwd = this.#opts.options.cwd
    if (!this.#sessionId && this.#opts.startIn) {
      // A new session starts where its first message should run: inside the
      // thread's repo when it has one, as Claude Code starts in a repo
      // locally. Its checkout comes before the first message.
      await this.#firstMessage()
      this.#cwd = this.#opts.startIn(this.#repoDirs)
    }
    for (;;) {
      const gen = ++this.#gen
      // A new query reads the workspace's CLAUDE.md as it is now.
      this.#restartPending = false
      this.#q = this.#opts.query({
        prompt: this.#input(gen),
        options: {
          ...this.#opts.options,
          cwd: this.#cwd,
          permissionMode: this.#mode as PermissionMode,
          model: this.#model ?? this.#opts.options.model,
          mcpServers: { ...this.#opts.options.mcpServers, ...this.#opts.mcpServers?.() },
          resume: this.#sessionId,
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
      if (this.#restarting) {
        this.#restarting = false
        this.#release()
      }
      try {
        for await (const msg of this.#q) this.#forward(msg)
      } catch (err) {
        if (!this.#restarting) throw err
      }
      if (!this.#restarting) return
      this.#log(
        this.#sessionId
          ? 'restarted the SDK query to load the workspace CLAUDE.md'
          : 'started a new session',
      )
    }
  }

  /** Waits until a message is queued and no checkout is under way. */
  async #firstMessage(): Promise<void> {
    while (this.#holds > 0 || !this.#queue.length) {
      let wake!: () => void
      await new Promise<void>((resolve) => (this.#wake = wake = resolve))
      if (this.#wake === wake) this.#wake = null
    }
  }

  /** Checks out repos, reports the workspace, and makes their skills and
   * CLAUDE.md the agent's: skills at once, CLAUDE.md by restarting the
   * query when the session is next idle. Messages wait meanwhile. */
  async checkout(repos: string[]): Promise<Checkout | null> {
    const ws = this.#opts.workspace
    if (!ws) return null
    this.#holds++
    try {
      const result = await ws.checkout(repos)
      this.#repoDirs = result.repos.filter((r) => r.dir).map((r) => r.dir)
      this.#opts.send({ type: 'workspace', repos: result.repos, skills: result.skills })
      if (result.skills.length) {
        try {
          await this.#q?.reloadSkills()
        } catch (err) {
          this.#log(`reload skills: ${String(err)}`)
        }
      }
      if (result.claudeMdChanged) this.#restartPending = true
      return result
    } catch (err) {
      this.#log(`checkout ${repos.join(', ')}: ${String(err)}`)
      return null
    } finally {
      this.#release()
      this.#maybeRestart()
    }
  }

  #release(): void {
    this.#holds--
    this.#wake?.()
  }

  /** Restarts the query if CLAUDE.md changed and nothing would be cut off:
   * no turn and no background task running. */
  #maybeRestart(): void {
    if (!this.#restartPending || this.#restarting || !this.#q) return
    if (this.#turn !== 'idle' || this.#tasks.length || this.#holds) return
    this.#restartPending = false
    this.#restarting = true
    this.#holds++
    this.#q.close()
  }

  /** Drops the session: the next query starts without resume, in the same
   * directory, keeping queued messages. A running turn is cut off. */
  #newSession(): void {
    this.#sessionId = undefined
    this.#opts.clearSessionId?.()
    if (!this.#q || this.#restarting) return
    this.#restartPending = false
    this.#restarting = true
    this.#holds++
    this.#q.close()
  }

  /** Acts on a frame from the controller. */
  async handle(frame: DownFrame): Promise<void> {
    switch (frame.type) {
      case 'checkout':
        await this.checkout(frame.repos)
        return
      case 'files': {
        // Answered on the side: a slow git must not hold up other frames.
        const files = this.#opts.files
        void (
          files
            ? files.answer(frame)
            : Promise.resolve({ error: 'this session has no file browser' })
        ).then((a) => this.#opts.send({ type: 'files_result', id: frame.id, ...a }))
        return
      }
      case 'user':
        if (this.#seen.has(frame.messageId)) return
        this.#seen.add(frame.messageId)
        this.#queue.push({
          messageId: frame.messageId,
          text: frame.text,
          attachments: frame.attachments ?? [],
        })
        this.#wake?.()
        return
      case 'new_session':
        this.#newSession()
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
    if (!q) {
      // Before the first query: kept for it.
      if (frame.type === 'set_mode') this.#setMode(frame.mode)
      if (frame.type === 'set_model') this.#model = frame.model ?? undefined
      return
    }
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

  /** The prompt stream: a message counts as delivered when the SDK pulls it.
   * A stream whose query was restarted stops before taking another. */
  async *#input(gen: number): AsyncGenerator<SDKUserMessage> {
    for (;;) {
      if (gen !== this.#gen) return
      if (this.#holds > 0 || !this.#queue.length) {
        // Cleared only if still ours: after a restart the new stream's may
        // be there.
        let wake!: () => void
        await new Promise<void>((resolve) => (this.#wake = wake = resolve))
        if (this.#wake === wake) this.#wake = null
        continue
      }
      const next = this.#queue.shift()!
      let content: Content = next.text
      if (next.attachments.length && this.#opts.content) {
        try {
          content = await this.#opts.content(next.messageId, next.text, next.attachments)
        } catch (err) {
          this.#log(`attachments of message ${next.messageId}: ${String(err)}`)
          content = `${next.text}\n\n(agent-hub could not attach the files sent with this message: ${String(err)})`
        }
        if (gen !== this.#gen) {
          // Restarted meanwhile: the new stream sends it.
          this.#queue.unshift(next)
          return
        }
      }
      this.#opts.send({ type: 'delivered', messageId: next.messageId })
      if (!this.#sdkReportsState) this.#setState('running', this.#tasks, this.#mode)
      yield {
        type: 'user',
        message: { role: 'user', content },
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
          this.#sessionId = msg.session_id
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
    this.#maybeRestart()
  }

  /** Refuses Bash commands agent-hub never allows, telling the model why and
   * the controller what, for the audit log and the transcript. Commands that
   * need the user's approval on GitHub are asked about first, in every mode:
   * approving the card grants them at the github-proxy. */
  #checkBash: HookCallback = async (input, toolUseID) => {
    if (input.hook_event_name !== 'PreToolUse') return {}
    const toolInput = (input.tool_input ?? {}) as Record<string, unknown>
    const command = typeof toolInput.command === 'string' ? toolInput.command : ''
    let v = checkCommand(command)
    if (!v) {
      const asks = classifyApproval(command)
      if (!asks.length) return {}
      const { approvals, refused } = await resolveApprovals(asks, input.cwd, this.#git)
      v = refused ?? null
      if (!v && !approvals.length) return {}
      if (!v) {
        if (toolUseID) this.#asks.set(toolUseID, approvals)
        return {
          hookSpecificOutput: {
            hookEventName: 'PreToolUse',
            permissionDecision: 'ask',
            permissionDecisionReason: `Needs your approval on GitHub: ${approvals.map((a) => a.summary).join('; ')}`,
          },
        }
      }
    }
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
      toolUseID?: string
    },
  ): Promise<PermissionResult> {
    const id = randomUUID()
    const approvals = opts.toolUseID ? this.#asks.get(opts.toolUseID) : undefined
    if (opts.toolUseID) this.#asks.delete(opts.toolUseID)
    // An approval covers one command: never a rule for the next one.
    const suggestions = opts.suggestions?.length && !approvals ? opts.suggestions : undefined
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
        approvals,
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
