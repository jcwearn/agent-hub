// agent-hub's own tools for the model, served in-process by the SDK.
import { randomUUID } from 'node:crypto'
import { createSdkMcpServer, tool } from '@anthropic-ai/claude-agent-sdk'
import { z } from 'zod'
import { maxImageBlock } from './attachments.ts'
import type { Outgoing } from './relay.ts'
import { readWorkspaceImage } from './screenshot.ts'
import type { Checkout } from './workspace.ts'

/** The MCP server's name, and the tool names the model sees. */
export const serverName = 'agent-hub'
export const agentHubTools = [
  `mcp__${serverName}__request_user_action`,
  `mcp__${serverName}__checkout_repo`,
  `mcp__${serverName}__request_secret`,
  `mcp__${serverName}__await_merge`,
  `mcp__${serverName}__attach_screenshot`,
]

/** What checkout_repo needs: the controller's check that agents may work in
 * the repo (which records it as the thread's), and the checkout itself. */
export interface Repos {
  add(name: string): Promise<{ repo: string } | { error: string }>
  checkout(repos: string[]): Promise<Checkout | null>
}

/** Asks the controller to add a repo to the thread: POST /session/repos on
 * its session port, with the session's token. */
export function controllerRepos(
  controllerUrl: string,
  token: string,
  fetchFn: typeof fetch = fetch,
): Repos['add'] {
  const url = new URL(controllerUrl)
  url.protocol = url.protocol === 'wss:' ? 'https:' : 'http:'
  url.pathname = '/session/repos'
  return async (name) => {
    try {
      const resp = await fetchFn(url, {
        method: 'POST',
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
        body: JSON.stringify({ name }),
      })
      const body = (await resp.json()) as { repo?: string; error?: string }
      if (resp.ok && body.repo) return { repo: body.repo }
      return { error: body.error ?? `agent-hub answered ${resp.status}` }
    } catch (err) {
      return { error: `could not reach agent-hub: ${String(err)}` }
    }
  }
}

/** checkout_repo adds a repo to the thread and checks it out. Its skills are
 * usable at once; its CLAUDE.md loads when the turn ends. */
export function checkoutRepo(repos: Repos) {
  return tool(
    'checkout_repo',
    'Check out another GitHub repo into the workspace, as /workspace/<name>, and add it to this ' +
      'thread. If a repo you need to read or change is not under /workspace, call this first, ' +
      'then use Read, Grep and Glob on it: do not read its files through `gh api` or clone it ' +
      'elsewhere, since every such command needs the user to approve it. Checking out changes ' +
      'nothing in the repo or for the user, so it is fine in plan mode. ' +
      "Only repos agent-hub's GitHub App is installed on can be checked out; git clone " +
      'cannot reach the others. Its skills become usable at once, as <name>-<skill>. Its ' +
      'CLAUDE.md is loaded from the next turn: read /workspace/<name>/CLAUDE.md yourself if you ' +
      'need it now.',
    {
      name: z.string().min(1).max(200).describe('owner/name, or just the name'),
    },
    async (args) => {
      const fail = (text: string) => ({ content: [{ type: 'text' as const, text }], isError: true })
      const added = await repos.add(args.name)
      if ('error' in added) return fail(added.error)
      const result = await repos.checkout([added.repo])
      const state = result?.repos.find((r) => r.repo.toLowerCase() === added.repo.toLowerCase())
      if (!state?.dir) return fail(state?.error || `${added.repo} could not be checked out`)
      const skills = result!.skills.filter((s) => s.repo === state.repo).map((s) => s.name)
      return {
        content: [
          {
            type: 'text' as const,
            text:
              `${state.repo} is checked out at /workspace/${state.dir}. ` +
              (skills.length ? `Its skills: ${skills.join(', ')}. ` : 'It has no skills. ') +
              'Its CLAUDE.md loads from the next turn.',
          },
        ],
      }
    },
    // Read-only as far as the user's code goes: a clone into this session's
    // own workspace. The hint lets plan mode run it without a prompt.
    { annotations: { readOnlyHint: true, idempotentHint: true } },
  )
}

/** request_user_action raises a handoff card and returns at once: the
 * user's answer arrives later as a message, which starts a turn of its own. */
export function requestUserAction(send: (frame: Outgoing) => void) {
  return tool(
    'request_user_action',
    'Ask the user to do a step you cannot do from this session: run a command with access you do not have ' +
      '(the cluster, a cloud console, a login), click something in a UI, or check something by eye. ' +
      'It shows them a card with your commands to copy, and returns at once without the answer. ' +
      'Do not wait or poll: go on with other work, or end your turn. Their answer (done, done with the ' +
      'output, or declined with a reason) arrives as a new message starting "Handoff card". ' +
      'Never put a secret value in the commands.',
    {
      title: z.string().min(1).max(200).describe('What to do, in a few words'),
      why: z
        .string()
        .min(1)
        .max(4000)
        .describe('Why the session cannot do it, and why it is needed'),
      branch: z
        .string()
        .max(255)
        .optional()
        .describe(
          'The branch the commands must run on, if any; the card adds the fetch and switch',
        ),
      commands: z
        .array(z.string().min(1).max(4000))
        .max(30)
        .describe('Commands to run, in order; empty for a step that is not a command'),
      expected_outcome: z
        .string()
        .min(1)
        .max(4000)
        .describe('What the user should see when it worked'),
    },
    async (args) => {
      const id = randomUUID()
      send({
        type: 'user_action',
        id,
        title: args.title,
        why: args.why,
        branch: args.branch ?? '',
        commands: args.commands,
        expected: args.expected_outcome,
        kind: 'action',
        repo: '',
      })
      return {
        content: [
          {
            type: 'text',
            text:
              `Handoff card ${id} is in front of the user. Their answer will arrive as a message ` +
              'starting "Handoff card"; do not wait for it here.',
          },
        ],
      }
    },
  )
}

/** await_merge raises a merge card with a Merged button, and returns at once:
 * agent-hub checks GitHub before it sends the agent "merged". */
export function awaitMerge(send: (frame: Outgoing) => void) {
  return tool(
    'await_merge',
    'After you open a pull request and need it merged before going on, call this instead of asking ' +
      'the user to type "merged". It shows them a card with a Merged button and returns at once. ' +
      'Do not wait or poll: end your turn. When they click it, agent-hub checks on GitHub that the pull ' +
      'request from the branch merged into the default branch, and you get a message starting ' +
      '"Merge card". If they decline, that message says not yet, with their reason.',
    {
      repo: z.string().min(3).max(200).describe('The repo, owner/name'),
      branch: z.string().min(1).max(255).describe("The pull request's head branch"),
      pr_url: z.string().max(500).optional().describe("The pull request's URL, shown on the card"),
    },
    async (args) => {
      const id = randomUUID()
      send({
        type: 'user_action',
        id,
        title: `Merge the pull request from ${args.branch}`,
        why: args.pr_url || `${args.repo}, branch ${args.branch}`,
        branch: args.branch,
        commands: [],
        expected: 'The pull request is merged on GitHub.',
        kind: 'merge',
        repo: args.repo,
      })
      return {
        content: [
          {
            type: 'text',
            text:
              `Merge card ${id} is in front of the user. Their answer will arrive as a message ` +
              'starting "Merge card"; end your turn, do not wait for it here.',
          },
        ],
      }
    },
  )
}

/** attach_screenshot shows a workspace image in chat (and to the model) as
 * the tool's own result; readWorkspaceImage is the gate on the path. */
export function attachScreenshot(workspace: string) {
  return tool(
    'attach_screenshot',
    'Show the user a screenshot in chat: a PNG, JPEG, GIF or WebP file inside the workspace, under ' +
      `${maxImageBlock} bytes, such as one \`make screenshots\` wrote to web/screenshots/. Attach the few ` +
      'that show a UI change. Symlinks and files under .home or .git are refused.',
    {
      path: z.string().min(1).max(1024).describe('The image, absolute or relative to /workspace'),
    },
    async (args) => {
      const img = await readWorkspaceImage(workspace, args.path)
      if ('error' in img) {
        return { content: [{ type: 'text' as const, text: img.error }], isError: true }
      }
      return {
        content: [
          { type: 'image' as const, data: img.data, mimeType: img.mimeType },
          { type: 'text' as const, text: `${args.path} is shown in chat.` },
        ],
      }
    },
    { annotations: { readOnlyHint: true } },
  )
}

/** What request_secret sends the controller: names and descriptions of the
 * Bitwarden secrets to create, never a value. */
export interface SecretRequest {
  repo: string
  branch: string
  path: string
  keys: { name: string; description: string; kind: 'entered' | 'random' }[]
}

/** The controller's answer: the card raised, or why it was refused. */
export type SecretAnswer =
  | { id: string; approval: boolean; keys: { name: string; class: string; reasons?: string[] }[] }
  | { error: string }

/** Asks the controller to check an ExternalSecret and raise a secret card:
 * POST /session/secrets on its session port, with the session's token. */
export function controllerSecrets(
  controllerUrl: string,
  token: string,
  fetchFn: typeof fetch = fetch,
): (req: SecretRequest) => Promise<SecretAnswer> {
  const url = new URL(controllerUrl)
  url.protocol = url.protocol === 'wss:' ? 'https:' : 'http:'
  url.pathname = '/session/secrets'
  return async (req) => {
    let resp: Response
    try {
      resp = await fetchFn(url, {
        method: 'POST',
        headers: { Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
        body: JSON.stringify(req),
      })
    } catch (err) {
      return { error: `could not reach agent-hub: ${String(err)}` }
    }
    let body: { id?: string; approval?: boolean; keys?: []; error?: string }
    try {
      body = (await resp.json()) as typeof body
    } catch {
      // The session port answers a plain 404 when agent-hub has no GitHub
      // App, and so no route for secret cards.
      return {
        error:
          'agent-hub cannot raise secret cards here (no GitHub App); use request_user_action instead',
      }
    }
    if (resp.ok && body.id) return { id: body.id, approval: !!body.approval, keys: body.keys ?? [] }
    return { error: body.error ?? `agent-hub answered ${resp.status}` }
  }
}

/** request_secret asks the user to create Bitwarden secrets that an
 * ExternalSecret on the agent's branch reads. The controller checks the file
 * first; the user's answer arrives later as a message. */
export function requestSecret(raise: (req: SecretRequest) => Promise<SecretAnswer>) {
  return tool(
    'request_secret',
    'Ask the user to create the Bitwarden secrets an ExternalSecret reads, after you have written it on ' +
      'your own agent/ branch in the cluster repo and pushed it (follow its /add-secret skill: names ' +
      '<namespace>.<secret>.<key>, or an existing shared.<name>.<key>). agent-hub checks the file on the ' +
      'branch and either refuses, saying why, or shows the user a card with each Bitwarden name to create. ' +
      'Keys outside your own namespace, shared keys, Cloudflare keys and keys already in use need the ' +
      'user to approve first. List exactly the keys your branch adds to the file. Values never pass ' +
      'through you or agent-hub: never ask for one, print one or put one in a description. Open the PR ' +
      'as a draft and keep it a draft until the answer says the values were created. The answer arrives ' +
      'as a message starting "Secret card"; do not wait for it. For anything else, use ' +
      'request_user_action: a GitHub Actions secret (gh secret set), secrets.enc.env, a SOPS file, or a ' +
      'changed value that needs a force-sync.',
    {
      repo: z.string().min(1).max(200).describe('The cluster repo, as owner/name'),
      branch: z.string().min(1).max(255).describe('Your branch with the ExternalSecret, pushed'),
      externalsecret_path: z
        .string()
        .min(1)
        .max(512)
        .describe('The ExternalSecret file, relative to the repo root'),
      keys: z
        .array(
          z.object({
            bitwarden_name: z
              .string()
              .min(1)
              .max(200)
              .describe('The remoteRef.key, e.g. demo.demo-app.API_TOKEN'),
            description: z
              .string()
              .min(1)
              .max(300)
              .describe('One line on what the value is and where the user gets it; never a value'),
            kind: z
              .enum(['entered', 'random'])
              .describe('entered: the user has or fetches the value; random: they generate one'),
          }),
        )
        .min(1)
        .max(50)
        .describe('Every key your branch adds to the file'),
    },
    async (args) => {
      const answer = await raise({
        repo: args.repo,
        branch: args.branch,
        path: args.externalsecret_path,
        keys: args.keys.map((k) => ({
          name: k.bitwarden_name,
          description: k.description,
          kind: k.kind,
        })),
      })
      if ('error' in answer) {
        return { content: [{ type: 'text' as const, text: answer.error }], isError: true }
      }
      const risky = answer.keys
        .filter((k) => k.class === 'approval')
        .map((k) => `${k.name} (${(k.reasons ?? []).join('; ')})`)
      return {
        content: [
          {
            type: 'text' as const,
            text:
              `Secret card ${answer.id} is in front of the user` +
              (risky.length ? `, as an approval first for: ${risky.join(', ')}` : '') +
              '. Open the PR as a draft if you have not; leave draft only after the answer says the ' +
              'values were created. The answer arrives as a message starting "Secret card"; do not ' +
              'wait for it here.',
          },
        ],
      }
    },
  )
}

export function agentHubServer(
  send: (frame: Outgoing) => void,
  repos: Repos,
  raiseSecret: (req: SecretRequest) => Promise<SecretAnswer>,
  workspace: string,
) {
  return createSdkMcpServer({
    name: serverName,
    tools: [
      requestUserAction(send),
      checkoutRepo(repos),
      requestSecret(raiseSecret),
      awaitMerge(send),
      attachScreenshot(workspace),
    ],
  })
}
