// The session's only way to GitHub with credentials: gh and git talk to this
// forwarder, which sends their requests to the controller's github-proxy with
// the session token. No GitHub token exists in the pod, and the session token
// is never written to a git or gh config.
//
// - gh, through its `http_unix_socket` setting, sends every request over a
//   unix socket as plain HTTP, still addressed to api.github.com.
// - git rewrites the owner's https://github.com/ URLs to http://github.com/
//   and uses this loopback port as their HTTP proxy, so requests arrive in
//   absolute form. Remotes still read as github.com, which gh needs to find
//   the repo.
import { chmodSync, rmSync } from 'node:fs'
import http, {
  type IncomingHttpHeaders,
  type IncomingMessage,
  type ServerResponse,
} from 'node:http'
import https from 'node:https'
import type { AddressInfo } from 'node:net'

export interface ForwarderOptions {
  /** The controller's github-proxy, e.g. http://agent-hub.agent-hub.svc:8081/github. */
  proxyUrl: string
  token: string
  /** Where gh connects. */
  socketPath: string
  /** The loopback port git connects to; 0 picks a free one (tests). */
  gitPort: number
  log?: (msg: string) => void
}

/** Request headers never passed on: the client's own credentials, and
 * hop-by-hop headers that belong to this connection only. */
const droppedRequest = new Set([
  'authorization',
  'proxy-authorization',
  'cookie',
  'host',
  'connection',
  'keep-alive',
  'proxy-connection',
  'te',
  'trailer',
  'transfer-encoding',
  'upgrade',
])

const droppedResponse = new Set([
  'connection',
  'keep-alive',
  'transfer-encoding',
  'trailer',
  'upgrade',
])

/** Maps a gh request to the proxy, or null for a host it may not reach. */
export function apiTarget(host: string | undefined, path: string): string | null {
  const h = (host ?? '').toLowerCase().replace(/:443$/, '')
  if (h !== 'api.github.com' || !path.startsWith('/')) return null
  if (path === '/graphql' || path.startsWith('/graphql?'))
    return '/graphql' + path.slice('/graphql'.length)
  return '/api' + path
}

const gitPath =
  /^\/[A-Za-z0-9._-]+\/[A-Za-z0-9._-]+\/(info\/refs|git-upload-pack|git-receive-pack)(\?.*)?$/

/** Maps a proxied git request (http://github.com/{owner}/{repo}/...) to the
 * proxy, or null for any other host, and anything but smart-HTTP. */
export function gitTarget(requestUrl: string): string | null {
  const prefix = 'http://github.com/'
  if (!requestUrl.toLowerCase().startsWith(prefix)) return null
  const path = requestUrl.slice(prefix.length - 1)
  return gitPath.test(path) && !/\/\.\.?\//.test(path) ? '/git' + path : null
}

export class Forwarder {
  #opts: ForwarderOptions
  #base: URL
  #log: (msg: string) => void
  #api: http.Server
  #git: http.Server

  constructor(opts: ForwarderOptions) {
    this.#opts = opts
    this.#base = new URL(opts.proxyUrl)
    this.#log = opts.log ?? ((msg) => console.error(`ghforward: ${msg}`))
    this.#api = http.createServer((req, res) => {
      const target = apiTarget(req.headers.host, req.url ?? '')
      if (target === null) {
        refuse(
          res,
          `agent-hub: gh can reach only api.github.com through the github-proxy, not ${req.headers.host}`,
        )
        return
      }
      this.#forward(target, req, res)
    })
    this.#git = http.createServer((req, res) => {
      const target = gitTarget(req.url ?? '')
      if (target === null) {
        refuse(
          res,
          'agent-hub: only git smart-HTTP for github.com repositories goes through the github-proxy',
        )
        return
      }
      this.#forward(target, req, res)
    })
  }

  /** Starts both listeners and returns the git port. */
  async start(): Promise<number> {
    rmSync(this.#opts.socketPath, { force: true })
    await new Promise<void>((resolve, reject) => {
      this.#api.once('error', reject)
      this.#api.listen(this.#opts.socketPath, resolve)
    })
    chmodSync(this.#opts.socketPath, 0o600)
    await new Promise<void>((resolve, reject) => {
      this.#git.once('error', reject)
      this.#git.listen(this.#opts.gitPort, '127.0.0.1', resolve)
    })
    return (this.#git.address() as AddressInfo).port
  }

  async stop(): Promise<void> {
    for (const s of [this.#api, this.#git]) {
      s.closeAllConnections()
      await new Promise<void>((resolve) => s.close(() => resolve()))
    }
  }

  #forward(target: string, req: IncomingMessage, res: ServerResponse): void {
    const headers: Record<string, string | string[]> = {}
    for (const [k, v] of Object.entries(req.headers)) {
      if (v !== undefined && !droppedRequest.has(k)) headers[k] = v
    }
    headers.authorization = `Bearer ${this.#opts.token}`
    const base = this.#base
    const client = base.protocol === 'https:' ? https : http
    const up = client.request(
      {
        protocol: base.protocol,
        hostname: base.hostname,
        port: base.port,
        method: req.method,
        // The path is passed through as sent, escapes and all: the proxy
        // decides on exactly what GitHub will see.
        path: base.pathname.replace(/\/$/, '') + target,
        headers,
      },
      (upRes) => {
        res.writeHead(upRes.statusCode ?? 502, responseHeaders(upRes.headers))
        upRes.pipe(res)
      },
    )
    up.on('error', (err) => {
      this.#log(`${req.method} ${target.split('?')[0]}: ${err.message}`)
      if (!res.headersSent) refuse(res, 'agent-hub: the github-proxy is unreachable', 502)
      else res.destroy()
    })
    req.pipe(up)
  }
}

function responseHeaders(h: IncomingHttpHeaders): Record<string, string | string[]> {
  const out: Record<string, string | string[]> = {}
  for (const [k, v] of Object.entries(h)) {
    if (v !== undefined && !droppedResponse.has(k)) out[k] = v
  }
  return out
}

function refuse(res: ServerResponse, message: string, code = 403): void {
  res.writeHead(code, { 'content-type': 'application/json; charset=utf-8' })
  res.end(JSON.stringify({ message }))
}
