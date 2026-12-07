# agent-hub

Self-hosted workbench for running Claude Code sessions against my repos.

The plan and its progress are in [`docs/plans/agent-hub/`](docs/plans/agent-hub/plan.md).

## Layout

| Path                 | What                                                                                                                  |
| -------------------- | --------------------------------------------------------------------------------------------------------------------- |
| `cmd/agent-hub`      | The one binary: `controller` (HTTP server) and `migrate` (schema, run as an init container)                           |
| `internal/store`     | Postgres access and embedded migrations; `storetest` gives other packages' tests a real database                      |
| `internal/server`    | JSON API (threads, chat, the SSE event stream), auth middleware, SPA serving                                          |
| `internal/sessions`  | Session pods: start, stop, cap and eviction, crash detection, workspace GC; session bearer tokens                     |
| `internal/credproxy` | Forwards session pods' Anthropic API calls with the OAuth token, which only the controller holds                      |
| `internal/relay`     | The controller's end of the session WebSocket: records the transcript, derives turns, sends controls down             |
| `internal/broker`    | In-process fan-out of a thread's events to the browsers watching it                                                   |
| `web/`               | The SPA (Vite, React, Tailwind, shadcn). `npm run build` writes `web/dist`, which is embedded into the binary         |
| `agent-host/`        | Runs in each session pod: one Claude Agent SDK session, relayed to the controller. Its own image, `agent-hub-session` |
| `testdata/protocol`  | Example frames of the session WebSocket protocol, decoded by both sides' tests                                        |
| `spike/`             | Phase 0's throwaway experiment, kept as it ran                                                                        |

## Developing

```sh
npm install
npm install --prefix agent-host
export DB_HOST=127.0.0.1:5432 DB_NAME=agenthub DB_USER=postgres DB_PASSWORD=... DB_SSLMODE=disable
go run ./cmd/agent-hub migrate
make run       # controller on :8080, authentication off
npm run dev    # SPA on :5173 with hot reload, proxying /api to :8080
```

`make test` and `make lint` run the Go code, the SPA and agent-host. The Go store tests start their own Postgres
through embedded-postgres; set `AGENT_HUB_TEST_DATABASE_URL` to use an existing one instead.

## Authentication

The controller trusts one header, set by the authenticating proxy in front of it (Envoy with
Pocket ID in the cluster), and admits only the users listed:

| Variable           | Meaning                                                    |
| ------------------ | ---------------------------------------------------------- |
| `AUTH_HEADER`      | The header naming the signed-in user, e.g. `X-Auth-Email`  |
| `ALLOWED_USERS`    | Comma-separated users admitted, matched case-insensitively |
| `INSECURE_NO_AUTH` | `true` turns authentication off. Local development only    |

With neither an allowlist nor `INSECURE_NO_AUTH=true`, every request but the health checks is
refused.
