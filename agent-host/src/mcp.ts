// agent-hub's own tools for the model, served in-process by the SDK.
import { randomUUID } from 'node:crypto'
import { createSdkMcpServer, tool } from '@anthropic-ai/claude-agent-sdk'
import { z } from 'zod'
import type { Outgoing } from './relay.ts'

/** The MCP server's name, and the tool names the model sees. */
export const serverName = 'agent-hub'
export const agentHubTools = [`mcp__${serverName}__request_user_action`]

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

export function agentHubServer(send: (frame: Outgoing) => void) {
  return createSdkMcpServer({ name: serverName, tools: [requestUserAction(send)] })
}
