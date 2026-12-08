// agent-host: runs one Claude Agent SDK session in a session pod and relays it
// to the controller. Configuration comes from the pod spec the controller
// renders (internal/sessions).
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { dirname, join } from 'node:path'
import { query, type PermissionMode } from '@anthropic-ai/claude-agent-sdk'
import { Forwarder } from './ghforward.ts'
import { Host } from './host.ts'
import { agentHubServer, agentHubTools, serverName } from './mcp.ts'
import { Relay } from './relay.ts'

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

mkdirSync(stateDir, { recursive: true })
const resume = existsSync(sessionFile)
  ? readFileSync(sessionFile, 'utf8').trim() || undefined
  : undefined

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
}
delete env.SESSION_TOKEN

let relay: Relay
const host = new Host({
  query,
  resume,
  options: {
    cwd: workspace,
    permissionMode: (process.env.START_MODE || 'acceptEdits') as PermissionMode,
    includePartialMessages: true,
    settingSources: ['user', 'project', 'local'],
    skills: 'all',
    model: process.env.MODEL || undefined,
    env,
    stderr: (line) => process.stderr.write(line),
    // agent-hub's own tools, which only raise cards: never a permission
    // prompt for them.
    mcpServers: { [serverName]: agentHubServer((frame) => relay.send(frame)) },
    allowedTools: agentHubTools,
  },
  send: (frame) => relay.send(frame),
  saveSessionId: (id) => writeFileSync(sessionFile, id),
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
