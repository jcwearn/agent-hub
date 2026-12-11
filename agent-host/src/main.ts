// agent-host: runs one Claude Agent SDK session in a session pod and relays it
// to the controller. Configuration comes from the pod spec the controller
// renders (internal/sessions).
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'
import { query, type PermissionMode } from '@anthropic-ai/claude-agent-sdk'
import { controllerAttachments, messageContent } from './attachments.ts'
import { Files } from './files.ts'
import { Forwarder } from './ghforward.ts'
import { Host } from './host.ts'
import {
  agentHubServer,
  agentHubTools,
  controllerRepos,
  controllerSecrets,
  serverName,
} from './mcp.ts'
import { Relay } from './relay.ts'
import { Workspace } from './workspace.ts'

function required(name: string): string {
  const v = process.env[name]
  if (!v) {
    console.error(`agent-host: ${name} must be set`)
    process.exit(2)
  }
  return v
}

const controllerUrl = required('CONTROLLER_URL')
const token = required('SESSION_TOKEN')
const workspace = process.env.WORKSPACE ?? '/workspace'
const stateDir = join(workspace, '.agent-host')
const sessionFile = join(stateDir, 'session-id')
// Where the session started: a resumed session must start there again, as
// Claude Code keeps sessions per directory.
const cwdFile = join(stateDir, 'session-cwd')

mkdirSync(stateDir, { recursive: true })
const resume = existsSync(sessionFile)
  ? readFileSync(sessionFile, 'utf8').trim() || undefined
  : undefined

const startDir =
  (resume && existsSync(cwdFile) && readFileSync(cwdFile, 'utf8').trim()) || workspace

const sdkPackage = join(
  dirname(fileURLToPath(import.meta.resolve('@anthropic-ai/claude-agent-sdk'))),
  'package.json',
)
const sdkVersion = (JSON.parse(readFileSync(sdkPackage, 'utf8')) as { version: string }).version

// The CLI needs ANTHROPIC_BASE_URL and ANTHROPIC_AUTH_TOKEN (the session's own
// token, which works only through the controller's proxy). SESSION_TOKEN is
// the same value and only the relay needs it.
const env: Record<string, string | undefined> = {
  ...process.env,
  CLAUDE_AGENT_SDK_CLIENT_APP: 'agent-hub',
  // Smaller Read and MCP results (CLI defaults are 25000 tokens); the pod's
  // own env wins.
  CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS:
    process.env.CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS ?? '15000',
  MAX_MCP_OUTPUT_TOKENS: process.env.MAX_MCP_OUTPUT_TOKENS ?? '15000',
}
delete env.SESSION_TOKEN

let relay: Relay
const workspaceRepos = new Workspace(workspace)
const addRepo = controllerRepos(controllerUrl, token)
const raiseSecret = controllerSecrets(controllerUrl, token)
const fetchAttachment = controllerAttachments(controllerUrl, token)
const host: Host = new Host({
  query,
  resume,
  workspace: workspaceRepos,
  files: new Files(workspace),
  content: (messageId, text, refs) =>
    messageContent(workspace, messageId, text, refs, fetchAttachment),
  // agent-hub's own tools, which only raise cards or check out repos: never
  // a permission prompt for them. A new server for each query (a restart
  // makes one), as an instance serves one.
  mcpServers: () => ({
    [serverName]: agentHubServer(
      (frame) => relay.send(frame),
      {
        add: addRepo,
        checkout: (repos) => host.checkout(repos),
      },
      raiseSecret,
      workspace,
    ),
  }),
  startIn: (repoDirs) => {
    const dir = repoDirs.length === 1 ? join(workspace, repoDirs[0]) : workspace
    writeFileSync(cwdFile, dir)
    return dir
  },
  options: {
    cwd: startDir,
    // The whole workspace stays readable without prompts: repos added later
    // sit beside the one the session started in.
    additionalDirectories: [workspace],
    permissionMode: (process.env.START_MODE || 'acceptEdits') as PermissionMode,
    includePartialMessages: true,
    settingSources: ['user', 'project', 'local'],
    skills: 'all',
    model: process.env.MODEL || undefined,
    env,
    // Compact well before the model's window fills, and keep long Bash output
    // (default 30000 chars) in a file with a preview instead of in context.
    settings: { autoCompactWindow: 200_000, bashOutputMaxChars: 12_000 },
    stderr: (line) => process.stderr.write(line),
    allowedTools: agentHubTools,
  },
  send: (frame) => relay.send(frame),
  saveSessionId: (id) => writeFileSync(sessionFile, id),
  clearSessionId: () => rmSync(sessionFile, { force: true }),
})

relay = new Relay({
  url: controllerUrl,
  token,
  hello: () => ({ type: 'hello', resumeId: resume ?? null, sdkVersion }),
  onFrame: (frame) => void host.handle(frame),
  onOverflow: () => {
    console.error('agent-host: the controller has acknowledged nothing for too long; exiting')
    process.exit(1)
  },
})

process.on('SIGTERM', () => {
  relay.stop()
  process.exit(0)
})

// gh and git reach GitHub only through the controller's github-proxy; the
// entrypoint points them here. Without GITHUB_PROXY_URL they reach nothing.
const githubProxy = process.env.GITHUB_PROXY_URL
if (githubProxy) {
  await new Forwarder({
    proxyUrl: githubProxy,
    token,
    socketPath: process.env.GH_SOCKET ?? '/tmp/gh.sock',
    gitPort: Number(process.env.GIT_PROXY_PORT ?? 7071),
  }).start()
}

relay.start()
try {
  await host.run()
  relay.send({ type: 'error', message: 'the SDK session ended' })
} catch (err) {
  relay.send({ type: 'error', message: String(err) })
}
// Give the controller a moment to store the error before the pod fails.
const deadline = Date.now() + 5_000
while (relay.pending > 0 && Date.now() < deadline) await new Promise((r) => setTimeout(r, 100))
process.exit(1)
