// agent-hub's own tools for the model, served in-process by the SDK.
import { randomUUID } from 'node:crypto'
import { createSdkMcpServer, tool } from '@anthropic-ai/claude-agent-sdk'
import { z } from 'zod'
import type { Outgoing } from './relay.ts'
import type { Checkout } from './workspace.ts'

/** The MCP server's name, and the tool names the model sees. */
export const serverName = 'agent-hub'
export const agentHubTools = [
  `mcp__${serverName}__request_user_action`,
  `mcp__${serverName}__checkout_repo`,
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

export function agentHubServer(send: (frame: Outgoing) => void, repos: Repos) {
  return createSdkMcpServer({
    name: serverName,
    tools: [requestUserAction(send), checkoutRepo(repos)],
  })
}
