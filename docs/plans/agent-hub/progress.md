# Progress: agent-hub

## Current Status: In Progress (Phases 0–6 complete; Phase 7 next)

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 0. Spike: SDK in a restricted pod | Complete | 2026-12-06 | All 13 checks pass or are answered (`spike-findings.md`); token decision: controller-side credential proxy; findings folded into plan.md |
| 1. Skeleton and deploy | Complete | 2026-12-07 | 0.1.0 live at `agents.${DOMAIN}` (k3s-cluster #1311); passkey sign-in, create and rename verified |
| 2. Session runtime and chat | Complete | 2026-12-07 | 2.0–2.6 merged (#8–#13, #15; v0.7.0); k3s-cluster K1 (#1312) and K2 (#1313) deployed; every live acceptance check passed |
| 3. Guardrails and credential isolation | Complete | 2026-12-07 | 3.0–3.6 merged (#17–#23, 0.13.0); G1 done; k3s-cluster K1 (#1314), K2 (#1316) and the bot-login fix (#1318) deployed; R1 rulesets applied to the 9 public repos; every live check passed |
| 4. Claude Code parity | Complete | 2026-12-08 | Planned as 4.0–4.9 (agent-hub) and K1–K3 (k3s-cluster); 4.1–4.9 merged (#27–#34, #38, #39), mobile layout fixes (#37); K1–K3 deployed (k3s-cluster #1319, #1321, #1323; 0.24.0); live acceptance and phone re-check passed 2026-12-08; 0.25.0 deployed (k3s-cluster #1325) |
| 5. UI/UX | Complete | 2026-12-08 | 5.0–5.6 (#42–#48, 0.31.0) and the polish pass 5.7–5.10 (#49–#53, 0.35.0), deployed via k3s-cluster #1326 and #1327 |
| 6. Secret handoff | Complete | 2026-12-13 | 6.0–6.4 merged (#55, #63, #67, #70, #71, #72); K1 deployed (k3s-cluster #1335); live acceptance passed in thread 34 (k3s-cluster #1358, #1359); #71's screenshots added; follow-up #98 (attribution off, curl and crane) |
| 7. Audit and notifications | Not Started | — | — |
| 8. Multi-agent orchestration | Not Started | — | — |

## Handoff Notes
- 2026-12-03: Repo created (private) with the approved plan. Decisions: new repo (medic/alert-agent
  unchanged), React + TS SPA, NFS PVC per thread on a dedicated `truenas-nfs-sandbox` class,
  read-only cluster view for sandboxes, UI at `agents.${DOMAIN}`.
- Phase 0 uses its own Claude token, separate from medic's: generate it with `claude setup-token`
  and keep it out of git. The spike namespace isn't run by Flux, so it is a hand-made Secret (`spike/README.md`); the real deployment uses an ExternalSecret.
- 2026-12-03: Spike written. `spike/base` holds the agent-host (SDK 0.3.335, Node 24, run as `.ts`
  with no build), the cred-proxy and the init script; `spike/overlays/{direct,proxy}` are the two
  token experiments. Type-checked and smoke-tested locally; the init script has not yet run in a
  container.
- Next: apply `spike/overlays/direct`, create the secret, and work through the checks in
  `spike-findings.md`; then the `proxy` overlay. Record the token-handling decision, and fold any
  plan changes into plan.md (candidate: the SDK's `sessionStore` option for session persistence).
- 2026-12-06: Phase 0 complete. All 13 checks ran on the cluster (`direct`, then `proxy`), plus the
  AskUserQuestion card. Decision: controller-side credential proxy with per-session bearer tokens,
  built in Phase 2. Findings folded into plan.md: the sandbox export maps users to uid 1000; `tini`
  as PID 1; a bot git identity per session; repo skills via namespaced symlinks (autocomplete from
  directory names) and CLAUDE.md imports with a query restart on repo add; queued messages,
  background tasks and agent-initiated turns in the UI; usage from `rate_limit_event`; hub policy
  in `managedSettings`.
- The `agent-hub-spike` namespace is deleted (pod, PVC and the token Secret). The spike token itself
  is still valid: revoke it in claude.ai settings, or keep it for Phase 2 in Bitwarden.
- Next: Phase 1 (skeleton and deploy). It starts with the truenas-infra PR for the `k8s-nfs-sandbox`
  dataset, which must land before the k3s-cluster PR.
- 2026-12-07: Phase 1 started. truenas-infra #51 adds `pool/k8s-nfs-sandbox` (100 GiB refquota,
  hourly/24h snapshots). Decision: the export squashes to root/root like `k8s-nfs`, not to a uid-1000
  user (that would need a TrueNAS user, a group and a chowned dataset root); sessions set
  `safe.directory '*'` instead. The plan was corrected to match. Next: once #51 is merged and applied,
  the k3s-cluster PR (StorageClass `truenas-nfs-sandbox`, then `apps/agent-hub` via `/add-app`), and
  the agent-hub skeleton (Go controller, SPA, migrations, CI).
- 2026-12-07: truenas-infra #51 merged and applied (dataset, NFS share, hourly snapshot task; re-plan
  clean). k3s-cluster #1310 merged: `truenas-nfs-sandbox` is live and its `subDir` rendered intact.
  Skeleton PR: Go controller (`controller`, `migrate`), `threads` migration, JSON API
  (`/api/me`, `/api/threads` list/create/get/rename), header-allowlist auth that fails closed
  (`AUTH_HEADER`, `ALLOWED_USERS`, or `INSECURE_NO_AUTH=true`), CrossOriginProtection and a strict CSP,
  SPA embedded from `web/dist`. SPA: Vite/React/Tailwind/shadcn in `web/`, with `package.json` at the
  root for the shared node-ci workflow. CI: go-ci, node-ci, image build, labelled release. No codegen
  workflow, because there is no templ. Image `ghcr.io/jcwearn/agent-hub` is distroless, about 13 MB.
  Next: merge with `release:minor` to cut 0.1.0, then the k3s-cluster `apps/agent-hub` PR pinning
  that digest, plus the Renovate `repositories` entry.
- 2026-12-07: Phase 1 complete. agent-hub#5 merged and released 0.1.0. The repo and its GHCR
  package are now public: the cluster has no image pull secrets, and the full history was checked
  for private hostnames, addresses and credentials first. Because the repo is public, notes here
  must use placeholders (`${DOMAIN}`) for real values. k3s-cluster #1311 deploys `apps/agent-hub`:
  - Pocket ID client `agent-hub`, group `agent-hub-admins`.
  - Bitwarden `agent-hub.agent-hub-sso.{client-secret,ALLOWED_USERS}`.
  - CNPG with R2 backups at 03:30 UTC.
  - A NetworkPolicy that limits the controller to the gateway, DNS and its database.

  Verified on the cluster: secrets synced, CNPG healthy with continuous archiving, the first base
  backup taken by hand, anonymous and forged-header requests redirected to Pocket ID, and a
  passkey sign-in followed by create and rename (both in the controller's change log).
  Phase 2 adds what Phase 1 deliberately left out:
  - RBAC for session pods, PVCs and Secrets
  - the Claude token and the GitHub App
  - controller egress to the API server and HTTPS
  - controller metrics

  Renovate's GitHub App may need agent-hub added to its installation.
- Next: Phase 2 (session runtime and chat).
- 2026-12-07: Phase 2 planned as PR-sized steps in plan.md (2.0–2.6 in agent-hub, K1–K2 in
  k3s-cluster). Decisions:
  - New dependencies approved: client-go, coder/websocket, client_golang, react-markdown and
    remark-gfm.
  - The session image's toolchain stays minimal for now.
  - The GitHub App is created now, for its bot identity only.
  - The concurrency cap is 10 (not 4), and at the cap the longest-idle session is evicted.
  - A generic allow/deny permission card ships in Phase 2.
  - Token deltas are live-only, not persisted.
  - Session state stays on the PVC.
  - A baseline session NetworkPolicy ships in Phase 2.
  - The controller listens on 3 ports: 8080 (UI), 8081 (sessions) and 9090 (metrics).
  - `audit_events` starts now.

  Before K2: create the GitHub App (its name and noreply address go in `GIT_BOT_*`) and the
  Bitwarden value for K1. Next: 2.1 (schema and store) once this docs PR merges.
- 2026-12-07: 2.1 (schema and store). Three schema choices differ from the plan:
  - `threads` gets no `status` column. A thread's state comes from its live session and running
    turn, so a stored copy could only drift from them.
  - There is no PVC column. The PVC is named from the thread id, and garbage collection keys on
    `threads.updated_at`, which every event bumps.
  - `threads.last_seq` hands out event numbers. Bumping it locks the thread's row, so events
    commit in order and a reader never sees seq n+1 before n.

  User messages and their delivery or failure are transcript events (`user_message`,
  `message_delivered`, `message_failed`), written in the same transaction as the change. Session
  rows hold only the sha256 of the token: a CHECK enforces 32 bytes, and the hash is cleared when
  the session ends, which revokes it. `audit_events` refuses UPDATE, DELETE and TRUNCATE.
  Next: 2.2 (agent-host and the session image).
- 2026-12-07: 2.2 (agent-host and the session image). Choices that differ from plan.md:
  - Node 26 instead of 24. The image uses the same `node:26-slim` digest as the controller's build
    stage and `.node-version`, so Renovate bumps them together.
  - Tests use `node --test`, which Node 26 runs on `.ts` files directly, instead of vitest: one
    dependency fewer.

  How it works:
  - Protocol: sequenced frames up, resent after a reconnect past the controller's `welcome.acked`.
    Token deltas are unsequenced and live-only.
  - Turn state comes from the SDK's `session_state_changed` once the SDK reports it, and from
    `result` until then.
  - Background tasks come from `background_tasks_changed`, with ambient tasks left out.

  Local smoke test of the arm64 image (read-only root filesystem, uid 1000), all passing:
  - tini is PID 1, and the gitconfig has `safe.directory` and the bot identity.
  - agent-config is cloned on the first start and reset on a restart.
  - The 5 agent-config skills load (53 commands).

  Two things to do:
  - ~~After the first release, make the new GHCR package `agent-hub-session` public.~~ Done.
  - gh is pinned by hand. Renovate can't update its checksums, so bump the version and both
    checksums together.

  Next: 2.3 (session manager).
- 2026-12-07: 2.3 (session manager). `internal/sessions` with client-go and client_golang, at the same
  versions as medic. Choices that differ from plan.md:
  - Crash detection polls instead of watching. A reconcile pass every 15s
    (`SESSION_RECONCILE_INTERVAL`) lists the session pods. A pod that is gone or has exited means a
    crash. So does a session that hasn't connected within `SESSION_START_TIMEOUT` (5m) or has gone
    quiet longer than `SESSION_SILENCE_TIMEOUT` (2m). The same pass reaps idle sessions and deletes
    orphan pods and Secrets, and once an hour it runs workspace GC. Polling also handles a restart
    with no extra code, and 15s is fast enough for a chat UI.
  - `Ensure` returns as soon as the pod is created and doesn't wait for `hello`. Messages queue until
    agent-host connects (2.5).
  - Any request with a valid token counts as a heartbeat. The relay (2.5) will add heartbeats from
    WebSocket frames.
  - Each session's token lives in a Secret named after its pod. The pod reads it through
    `secretKeyRef` as `SESSION_TOKEN` and `ANTHROPIC_AUTH_TOKEN`, so the token never appears in the
    pod spec.
  - Sessions are off when `SESSION_IMAGE` is unset, so the 0.x deployment without RBAC keeps
    working. When it is set, a bad session setting stops the controller from starting.
  - The `:8081` listener only checks the bearer token for now. 2.4 adds the proxy routes and 2.5 the
    relay routes.

  K1 RBAC needs: pods create/get/list/delete; secrets create/get/list/delete; persistentvolumeclaims
  create/get/list/delete. Pod `watch` isn't needed.

  Next: 2.4 (credential proxy).
- 2026-12-07: 2.4 (credential proxy). `internal/credproxy` is an `httputil.ReverseProxy` mounted at
  `/anthropic/` on `:8081`, behind `sessions.Authenticate`. How it works:
  - Allowed requests are exactly `POST /v1/messages`, `POST /v1/messages/count_tokens` and
    `HEAD /api/hello`. The query string (`?beta=true`) passes through. Anything else gets 403
    before it reaches upstream.
  - Upstream, `Authorization`, `X-Api-Key` and `Cookie` are replaced by the real bearer token.
    `oauth-2025-04-20` is merged into the session's own `anthropic-beta` values. No
    `X-Forwarded-*` headers are sent.
  - The token file is checked with a stat on every request and read again when its mtime
    changes. If the file is briefly missing, the last good token is used. If there was never a
    token, the controller does not start.
  - `FlushInterval: -1`: SSE deltas pass through as they arrive.
  - Logs show method, path (without the query), status and thread, and nothing else. A test
    checks this.

  Metrics: `agent_hub_proxy_requests_total{thread,code}` and
  `agent_hub_claude_token_age_seconds`. The age comes from `CLAUDE_TOKEN_ISSUED`
  (`2006-01-02` or RFC 3339) when set. Otherwise it comes from the file's mtime, which is when
  ESO last wrote the file, not when the token was issued. K2 should set `CLAUDE_TOKEN_ISSUED`.

  Env: `CLAUDE_TOKEN_FILE` (default `/var/run/claude/token`), `ANTHROPIC_UPSTREAM` (default
  `https://api.anthropic.com`, https only), `CLAUDE_TOKEN_ISSUED`. The proxy runs only when
  sessions are on (`SESSION_IMAGE` is set).

  Still true, as in the spike: Bash in a session can use the subscription through the proxy, but
  it can't read the token.

  Next: 2.5 (relay, persistence, SSE, chat API).
- 2026-12-07: 2.5 (relay, persistence, SSE, chat API). New packages: `internal/relay`,
  `internal/broker`, `internal/store/storetest`, plus the chat endpoints in `internal/server/chat.go`.
  The dependency `coder/websocket` was approved in the plan.

  Two answers to questions the plan left open:
  - **When the SDK takes a message sent mid-turn.** The SDK's `streamInput` pulls each message from
    the prompt generator as soon as it's yielded, and writes it to the CLI's stdin. So `delivered`
    means "handed to the CLI". The CLI then decides whether the message joins the running turn or
    starts the next one. To check live in K2: what a mid-turn message looks like in the transcript,
    and whether the next turn is labelled correctly (see `pendingUser` below).
  - **Hijacked connections and `ReadTimeout`.** They don't inherit it: net/http clears the read
    deadline once a handler is running. The chat tests run the servers with a 300ms `ReadTimeout`
    and outlast it, so a regression would fail them.

  Turns are derived like this:
  - A `delivered` frame with no turn running starts a user turn.
  - `state: running`, or an `assistant` message, with no turn running starts an agent turn, unless
    a delivery is pending (`pendingUser`). In that case the turn is labelled the user's.
  - A `result` ends the turn: completed, interrupted (if an interrupt was sent), or failed. A
    `state: idle` ends any turn still open, in case the result never came.
  - `StartTurn`/`EndTurn` now append `turn_started`/`turn_ended` events in the same transaction.
    The manager publishes the `turn_ended` it causes, so a crash shows in the transcript too.

  Exactly-once despite resends:
  - New column `sessions.host_acked` (migration 0005). The welcome sends it, so the host knows
    where to resume.
  - `AppendHostEvent` stores an event and acks its frame in one transaction. Frames without an
    event are applied first and acked after, so a resend after a controller crash is harmless.
  - agent-host now ignores a `user` frame whose message id it has already queued. The controller
    resends every still-queued message on each hello.

  Persistence:
  - Complete SDK messages are stored as `sdk` events. Over 1 MiB, a marker
    (`type`, `uuid`, `truncated`, `bytes`) is stored instead.
  - If Postgres refuses a payload (say, a `\u0000` in a string), a `unstorable` marker is stored,
    so the host doesn't resend the frame forever.
  - Deltas are published live only, as SSE `event: delta` with no id.

  Other event kinds: `agent_state` (turn and non-ambient tasks), `permission_request`,
  `permission_decision` (with who decided), `agent_error`.

  SSE:
  - Subscribe first, then replay after `Last-Event-ID` (or `?after=`) in pages of 500, then stream
    live.
  - An event that arrives out of order or after a gap is filled in from the database, so a client
    sees every seq exactly once, in order.
  - A subscriber more than 1024 messages behind is dropped. Its client reconnects with
    `Last-Event-ID`.

  API changes:
  - `MarkMessageDelivered`/`MarkMessageFailed` now take the thread id, so a host can settle only
    its own thread's messages.
  - When every session is busy, the message is marked failed and the POST gets 503.
  - Controls sent while the host isn't connected get 409.
  - No `set_mode` endpoint yet: that's Phase 4.
  - The chat endpoints answer 503 when sessions are off.

  Next: 2.6 (chat UI, and delete `spike/`).
- 2026-12-07: 2.6 (chat UI). New: `web/src/lib/transcript.ts`, `web/src/lib/events.ts` and
  `web/src/components/chat/`. Also adds react-markdown and remark-gfm (approved in the plan), and
  deletes `spike/` along with its README row and lint and format ignores.

  How it works:
  - The transcript is a pure reducer over the event stream, so a reload (a replay from seq 0) and
    a live view end up the same. A stored event at or below the last seq seen is ignored.
  - `useThreadEvents` uses EventSource, which reconnects with `Last-Event-ID` on its own. If
    EventSource gives up, the hook reopens it after 5s with `?after=<last seq>`.
  - Session state comes from the events: `session` events (starting, stopped, crashed) and
    `agent_state` (running or idle). A pending permission card expires when its turn or session
    ends.
  - Sub-agent messages and deltas (those with `parent_tool_use_id` set) are left out. A sub-agent
    shows as its tool card.
  - Edit and Write diffs show the old text as removed lines and the new text as added lines, with
    no line matching.
  - Usage comes from the latest `rate_limit_event` per window (5h and 7d). The SDK doesn't
    document units, so `utilization` over 1 is read as a percent, and `resetsAt` under 1e12 as
    seconds. Check against real events in K2.
  - The model picker offers Default, Opus 5.5, Sonnet 5.5, Haiku 5.5 and Fable 5.2, plus the
    thread's current model if it's something else.
  - Enter sends, Shift+Enter is a newline. On touch devices (`pointer: coarse`), Enter is a newline
    and the button sends.

  Checked by eye against a throwaway mock server (not committed) with a sample transcript, on
  desktop and at 390px wide. The bundle is 515 KB, over Vite's 500 KB warning, mostly because of
  the markdown libraries. Lazy-loading them is an option if it matters.

  Next: K1 (k3s-cluster secret, RBAC and NetworkPolicy; draft until the Bitwarden value exists),
  then K2 after the release this PR triggers.
- 2026-12-07: Phase 2 complete. 2.6 merged (#15, v0.7.0). In k3s-cluster, K1 (#1312) added the
  Claude token ExternalSecret, the controller and session service accounts and RBAC, and the
  network policies. K2 (#1313) deployed 0.7.0 with the session image, the bot identity, the token
  file and a PodMonitor.
  - GitHub App `jcwearn-agent-hub`, created with no permissions and not installed.
    `GIT_BOT_NAME` and `GIT_BOT_EMAIL` were set with the name reversed (`agent-hub-jcwearn[bot]`)
    until Phase 3's live check caught it (k3s-cluster #1318). The id, 366170138, was right.
  - Live acceptance, run through a port-forward with the auth header:
    - Two sessions ran at once on different nodes.
    - Interrupting `sh -c 'while :; do :; done'` ended the turn as interrupted in about 3s. The
      loop was gone afterwards, with no zombies; tini is PID 1.
    - All sessions were reaped about 15 minutes after their last turn, audited as
      "idle for more than 15m0s".
    - Resuming a stopped thread started a new pod on the same PVC, and the agent recalled the
      earlier turn and the file it wrote.
    - The 11th session evicted the longest-idle one, audited as "stopped to make room for
      thread 12".
    - The session pod has no `CLAUDE_CODE_OAUTH_TOKEN` and no `/var/run/claude`, and its
      `ANTHROPIC_AUTH_TOKEN` is the session token. A stopped session's token gets 401 from the
      proxy. Proxy logs show method, path, status and thread only.
    - `git config user.email` in the pod is the bot's noreply address.
  - Things worth knowing:
    - The RBAC differs from the plan: there's no pod get or watch (the controller polls), and
      Secrets need `list`, for the startup cleanup.
    - Reloader on the controller is limited to the SSO and database Secrets. Token rotation
      relies on the proxy re-reading the file, because a restart would cut every session.
    - Read-only Bash such as `ls` runs without a card. Anything else, including commands with
      `${...}`, raises a permission card.
    - `CLAUDE_TOKEN_ISSUED` is a date, so the token's age counts from midnight UTC.
    - The session image has no `ps`; read `/proc` to inspect processes.
    - Threads 2–12 are leftover test threads ("Phase 2 acceptance A/B" and "Phase 2 eviction
      1–9"). Their PVCs are collected after 30 days. The UI can't delete threads yet.
  - Next: Phase 3 (guardrails and credential isolation). It needs a step breakdown like Phase 2's
    before any code.
- 2026-12-07: Phase 3 planned as PR-sized steps in plan.md: 3.0–3.6 in agent-hub, G1 (GitHub App
  setup, in the GitHub UI), K1–K2 in k3s-cluster, and R1 (rulesets). Decisions:
  - **Rulesets on public repos only.** On GitHub Free the API refuses rulesets and branch
    protection on private repos (403), and 11 of the 20 registry repos are private. On those, the
    proxy and the App's lack of `administration` are the only guards.
  - **gh and git reach github-proxy through a forwarder in agent-host.** With `http_unix_socket`
    in its config, gh sends plain HTTP over the socket with `Host: api.github.com` and github.com
    paths. This was checked locally against a stub (`GET /user`, `POST /graphql`). git uses
    `url.insteadOf` to a `127.0.0.1` port. The forwarder adds the session token, so no git or gh
    config holds one.
  - **New dependency approved:** `github.com/vektah/gqlparser/v2`, for parsing GraphQL mutations.
    The rate limiter is hand-written.
  - **The read-only cluster view moves into Phase 3:** kubectl, `view` plus read-only Flux CRDs,
    a projected SA token, and egress to the API server. The rest of the toolchain waits for
    Phase 4.
  - **Rate limits cover the GitHub proxy too,** because the App's hourly quota is shared.
  - **`managedSettings` is restrictive-only** (the SDK drops widening keys). It holds the deny
    rules, and `autoMode` and plugins go in the flag-tier `settings`. The capability policy text
    was corrected to match.
  - **The registry is the App installation's repo list** until Phase 4 syncs it from
    renovate.json.
  - **Approval-tier requests are refused** with "needs in-UI approval" and audited as
    `needs_approval`, until Phase 4's cards.

  Next: 3.1 (GitHub App client, token minting, registry) once this docs PR merges. G1 can happen
  any time. K1 stays a draft until the key is in Bitwarden.
- 2026-12-07: 3.1 (GitHub App client, token minting, registry). New package `internal/github`,
  adapted from medic. No new dependencies.
  - `App`:
    - Signs the JWT with the key from `GITHUB_APP_KEY_FILE`. The key is parsed again when the
      file's mtime changes, and the last good key is used while the file is briefly unreadable.
      The controller won't start if the key can't be read at all.
    - Finds the installation with `GET /app/installations` and requires exactly one.
    - `InstallationToken` refuses an empty repo list, as medic's does.
  - `Tokens.For(repos, Read|Write)`:
    - Repos are full names, and every one must be on the installation's account. A token is
      narrowed to their names.
    - Write asks for exactly G1's permissions: contents, pull_requests, issues, workflows and
      actions write; checks and metadata read. Read asks for read on the same set, without
      workflows.
    - One token per (access, repo set), reused until 5 minutes before it expires.
  - `Registry`:
    - Lists `GET /installation/repositories` (paged) with a token that has metadata:read and
      nothing else.
    - Lookups ignore case. Until the first refresh succeeds the registry is empty, so every repo
      is outside it.
    - A failed refresh keeps the last list.
  - Env:
    - `GITHUB_APP_ID` and `GITHUB_APP_KEY_FILE`, which must be set together. Both unset means
      off, with a warning.
    - `GITHUB_REGISTRY_REFRESH`, default 10m.
    - When the App is on, the controller only runs the registry refresh. `Tokens` is wired in
      with the proxy in 3.3.
  - Metrics: `agent_hub_github_tokens_total{result=minted|cached|error}` and
    `agent_hub_github_registry_repos`.
  - Tests use a fake GitHub that checks the JWT signature. A test also checks that the logs hold
    no token, no key and no `Bearer`.

  Next: 3.2 (policy engine).
- 2026-12-07: 3.2 (policy engine). New package `internal/ghproxy`. New dependency:
  `vektah/gqlparser/v2`, approved in the plan. Only its `parser` and `ast` packages are imported,
  and they use nothing outside the standard library. `levenshtein` shows up in go.sum because
  gqlparser's validator uses it, but it isn't compiled in.
  - `Policy{Bot, Facts}`:
    - The policy does no I/O. It asks `Facts` for what it needs: a repo's registry status and
      default branch, an issue or PR author, a GraphQL node's repo and author, and which thread
      created a ref.
    - Any lookup error is a deny.
    - A repo with no known default branch is refused, because without it a push to the default
      branch couldn't be recognised.
  - Verdicts are `Allow`, `Approve` (audited as `needs_approval`) and `Deny`. The strictest one
    wins, and every decision carries a reason and its repos.
  - REST:
    - GETs are allowed for registry repos and for paths outside `/repos/`.
    - Writes must match the rule table, and anything else is denied with a reason for each
      group: repo settings, refs/tags/releases, deletes, or not on the list.
    - A segment that decodes to empty, `.`, `..` or something containing a slash is refused, so
      no path can route differently at GitHub.
    - Closing someone else's issue or PR needs approval only when the PATCH changes nothing but
      `state` (and `state_reason`).
    - Labels always need approval.
  - GraphQL:
    - Every operation in the document is checked, not just the one the request names.
    - Mutation fields are collected through aliases, inline fragments and named fragments.
      Undefined or cyclic fragments are refused, and `@skip` is ignored.
    - Each rule reads the resolved `input` argument. A missing variable, or one with only a
      default value, is refused, because the parser doesn't resolve defaults.
    - Rules beyond the plan's list, to match REST: `updateIssue`, `convertPullRequestToDraft`,
      `addPullRequestReviewThread`, and closing the bot's own PR or issue.
  - git, per ref:
    - Delete, tags, refs outside `refs/heads/`, the default branch, and invalid ref names are
      denied.
    - Creating a branch is allowed only under `agent/`, and the decision sets `Create` so the
      proxy records the branch.
    - Pushing, force-pushes included, is allowed to the thread's own `agent/` branch.
    - Any other existing branch needs approval: another thread's, one made outside the hub, or
      `renovate/*`.
    - Recreating a deleted `agent/` branch that belonged to another thread also needs approval.
  - Tests: about 140 table cases, covering every row of the capability table and the evasions
    (alias, fragments, a mutation behind an allowed one, a second operation, encoded path
    tricks). A deliberately broken alias check made those cases fail, so they do test it.

  Next: 3.3 (the github-proxy handler).
- 2026-12-07: 3.3 (github-proxy handler). `ghproxy.Proxy` sits on `:8081` under `/github/`, behind
  `sessions.Authenticate`. It's on when both sessions and the GitHub App are configured, and the
  bot login comes from `GIT_BOT_NAME`. No new dependencies. Routes:
  - `/api/…`: REST, as gh sends it to api.github.com.
  - `/graphql`: POST only.
  - `/git/{owner}/{repo}[.git]/{info/refs,git-upload-pack,git-receive-pack}`.

  Choices that differ from plan.md:
  - The audit actor is `session:<id>`, with `thread_id` set, rather than `thread:<id>`, so a row
    names the exact pod. Kinds are `github.rest`, `github.graphql` and `github.git`. Targets look
    like `POST /repos/o/r/pulls`, `mutation a,b` and `push o/r refs/heads/x`. The payload holds
    the reason, the repos, the session, the mutation names, and a ref's old and new values.
  - A created `agent/*` ref is recorded once GitHub shows it at the pushed commit (up to 5
    tries), rather than by parsing receive-pack's side-band response. A push GitHub rejects
    records nothing.
  - gh sends every request over its socket, including the Actions-log redirect to blob storage.
    So the proxy follows a redirect from the API to another https host itself, with no
    credentials.

  Tokens:
  - Write tokens are minted only for the decision's repos.
  - REST reads use a read token for the repo. Reads outside `/repos/` and GraphQL queries use a
    read token over the registry.
  - git uses Basic `x-access-token`, and the receive-pack advertisement needs write.

  What reaches GitHub:
  - Only allowlisted request headers. Cookies, method overrides, `X-Forwarded-*` and the
    session's token are dropped.
  - Escaped paths and queries arrive unchanged.

  Refusals:
  - REST and GraphQL answer 403 with `{"message": "agent-hub policy: …"}`, which gh prints.
    Approval-tier requests say "needs approval in the agent-hub UI, which is not available yet".
  - A refused push reads its whole body, then answers in receive-pack's own format. Every ref
    is `ng`, so a single refused ref blocks the whole push. With side-band, the reasons also go
    to band 2, which git prints as `remote:`.
  - A push request without `report-status` gets a 403.
  - Signed pushes and malformed command lists are refused.
  - gzip push bodies are decompressed for the check and forwarded decompressed.
  - git's lone-flush credential probe passes through.

  Store:
  - Migration `0006_agent_refs.sql`: repo lower-cased, ref constrained to `refs/heads/agent/%`,
    and an FK to threads.
  - `RecordAgentRef` moves an existing ref to the thread recording it. The policy allows that
    only for a ref with no owner, or the same owner.
  - `AuditForThread` (oldest first) is added, for tests and for Phase 6's audit page.

  `github.Client` adds `IssueAuthor`, `Node` and `RefSHA`:
  - `Node` uses `RepositoryNode` and gives a bot author the REST spelling, `name[bot]`.
  - `RefSHA` counts only an exact ref match.

  Metric: `agent_hub_github_proxy_decisions_total{kind,verdict}`. Logs record the kind, target,
  verdict, reason and thread, and never a token or a body (a test checks this).

  Next: 3.4 (session wiring: forwarder, git/gh config, kubectl).
- 2026-12-07: G1 done by the owner. The App is installed on 20 repos: dotfiles-coder is out (it also
  leaves Renovate, k3s-cluster #1315) and renovate-config is in. The key is in Bitwarden. gh can't
  see a private App or its installation, so the K2 deploy's registry log is the first check.
  - For K2: `GITHUB_APP_ID=6104168` and `GITHUB_OWNER=jcwearn`, both plain env (the App ID is
    public; only the private key is a secret).
- 2026-12-07: K1 merged (k3s-cluster #1314), as a ready PR because the key already existed.
  - `agent-hub-github` is `SecretSynced` (1675 bytes).
  - `view` already includes `flux-view-flux-system` and the cert-manager and ESO view roles, so
    no extra ClusterRole.
  - `can-i` as `agent-hub-session`: no for Secrets (list and get), create pods, exec and deleting
    Kustomizations; yes for listing pods, `pods/log`, Kustomizations and ExternalSecrets.
- 2026-12-07: 3.4 (session wiring) in review.
  - `agent-host/src/ghforward.ts` is started by `main.ts` before the relay when `GITHUB_PROXY_URL`
    is set. gh's unix socket (`/tmp/gh.sock`, 0600) takes only `Host: api.github.com`, and maps
    `/graphql` to the proxy's GraphQL route and everything else to `/api/…`. The git port
    (`127.0.0.1:7071`) takes only absolute-form smart-HTTP for `http://github.com/{o}/{r}/…`.
    Both drop the client's Authorization, cookies and hop-by-hop headers, add the session token,
    pass paths through unchanged and stream both ways.
  - **A change from the plan, found in a local container test:** a plain `url.insteadOf` to
    `127.0.0.1` makes `git remote -v` show 127.0.0.1, and gh then refuses every repo command
    ("none of the git remotes … point to a known GitHub host"). It also sent every public clone
    to the proxy, including Claude Code's own `anthropics/claude-plugins-official` marketplace
    fetch at startup, which the registry refuses. So instead:
    - Only the owner's repos are rewritten, from `https://github.com/$GITHUB_OWNER/` (and the
      SSH forms) to `http://github.com/$GITHUB_OWNER/`.
    - `http.http://github.com/.proxy` points at the forwarder.
    - Remotes still read as github.com, and other owners' repos go direct and unauthenticated,
      as in 0.7.
  - The controller needs `GITHUB_OWNER` (required with `GITHUB_APP_ID`) and passes it, with
    `GITHUB_PROXY_URL`, to pods only when the App is configured. Without it, pods get no GitHub
    wiring and behave as 0.7 does.
  - `entrypoint.sh` clears its GitHub settings and writes them again on every start, so a
    restart leaves no duplicates (checked on a persistent volume). The agent-config fetch runs
    with `GIT_CONFIG_GLOBAL=/dev/null`.
  - `SESSION_KUBE_VIEW=true` sets `automountServiceAccountToken`, a kubelet-projected,
    rotating token.
  - The image adds kubectl 1.36.6 (the cluster's version), checksum-verified like gh.
  - Container check, against a stub controller that records requests:
    - `gh api user`, `gh api graphql` and `gh pr list`, from an SSH-form remote, reach
      `/github/api` and `/github/graphql` with the session bearer.
    - Clone and push reach `/github/git/…`, and the stub's 403 message prints as `remote:`.
    - `git ls-remote` for anthropics/claude-code goes direct.
    - Neither `~/.gitconfig` nor gh's config holds a token.
  - Next: 3.5 (managed settings and the PreToolUse hook). The plugin marketplace fetch above is
    direct and unauthenticated, so 3.5 can decide on plugins without it blocking anything.
- 2026-12-07: 3.4 merged (#21), and k3s-cluster #1315 (dotfiles-coder out of Renovate) merged.
- 2026-12-07: 3.5 (Claude settings and the PreToolUse hook) in review.
  - `agent-host/src/policy.ts` is pure.
    - `checkCommand` splits a line into simple commands: across `&&`, `||`, `;`, `|`, `&` and
      newlines, into `$(…)`, backticks and subshells, through `sh|bash -c`, `eval`, assignments
      and wrappers (`env`, `timeout N`, `nohup`, …), and with quotes and escapes removed.
    - Each command is then checked. gh, kubectl and helm skip their global options' values
      (`gh -R o/r pr merge`), and git skips `-C`/`-c`.
    - A line nested more than 8 levels deep is refused (`too-deep`) rather than passed unchecked.
  - Rules:
    - `gh-pr-merge`, `gh-repo-delete`, and `gh-api-delete` (`-X`, `-XDELETE`, `--method[=]`)
    - `git-push-delete` (`-d`, `--delete`, `--prune`, `:ref`) and `git-push-mirror`
    - `git-push-force` (`-f` in a cluster, `--force*`, `+refspec`). A force-push is allowed only
      when every target is named and is `agent/*` or `refs/heads/agent/*`, so a bare `git push -f`
      is refused.
    - `kubectl-get-secret` (get or edit; secret, secrets, `secret/x`, `cm,secret`, `Secrets.v1`)
    - `helm-get-values` (values, manifest or all)
  - `managedSettings` adds `Bash(...)` deny rules for the plain forms, plus
    `disableAutoMode: 'disable'`. There's no `disableAllHooks`/`allowManagedHooksOnly`: the SDK
    doesn't say whether its in-process hooks count as managed. Built-in plugins wait for the live
    init event at K2.
  - `host.ts` adds a PreToolUse matcher for Bash that denies with the reason and sends
    `policy_denied{toolName, input, rule, reason}`, a sequenced frame. Caller-supplied hooks are
    kept.
  - The relay writes the audit row first (kind `hook`, actor `session:<id>`, target the rule,
    decision `deny`, payload {session, tool, reason, input}), then the `policy_denied` event. A
    failure between the two means a resend, so the row may be duplicated but is never missing.
  - The web transcript shows it as an error notice: "Blocked `cmd`: reason".
  - Tests:
    - Policy: about 60 refused cases, evasions included, and about 20 allowed cases, such as mentions in
      quotes, comments, `grep`, `kubectl describe secret` and `-l app=secret`.
    - Host: the hook's output and the frame. Relay and chat: parsing, the event, and the audit
      row. Web: the notice. Fixtures are updated for both suites.
  - Next: 3.6 (rate limits). At K2's live check, confirm from the init event that
    `disableAutoMode` took effect, and that the hook fires for a `gh pr merge` the deny rules
    don't catch (`cd x && gh pr merge 1`).
- 2026-12-07: 3.5 merged (#22).
- 2026-12-07: 3.6 (per-session rate limits) in review.
  - `internal/ratelimit.Limiter` is a per-session token bucket (`PerMinute`, `Burst`) with an
    optional cap on requests in flight. A request counts until its handler returns, which for a
    streamed response is when the stream ends.
  - `Wrap` sits behind `sessions.Authenticate`, so an unauthenticated request is a 401 and never
    reaches a bucket. Neither proxy changed: main.go wraps each mount.
  - Over the limit:
    - The response is a 429 with `Retry-After`: the wait for one token, rounded up, and 1s for
      concurrency.
    - The body is in each client's own shape: Anthropic's `{"type":"error","error":{"type":
      "rate_limit_error",…}}`, which the CLI retries, and GitHub's `{"message":…}`, which gh
      prints.
    - The metric `agent_hub_rate_limited_total{proxy,reason}` counts it.
    - One `rate_limited` audit row is written per episode: actor `session:<id>`, target the
      proxy, and a payload with the reason and limits. An episode ends at the next admitted
      request.
  - A session's state is dropped after 10 minutes idle with nothing in flight (swept at most once
    a minute).
  - Env:
    - `ANTHROPIC_RATE` 60/min, `ANTHROPIC_BURST` 20, `ANTHROPIC_CONCURRENCY` 4
    - `GITHUB_RATE` 300/min, `GITHUB_BURST` 60, with no concurrency cap: a long clone or push
      shouldn't block the session's API calls
    - Invalid values stop the controller from starting.
  - Watch at K2: if the CLI's parallel subagents hit the concurrency cap of 4 in normal use (the
    metric would show `reason="concurrency"`), raise `ANTHROPIC_CONCURRENCY` in the deployment.
  - Next: cut the release, then K2 (k3s-cluster): new image digests; `GITHUB_APP_ID=6104168`,
    `GITHUB_OWNER=jcwearn` and `GITHUB_APP_KEY_FILE`, with the `agent-hub-github` key mounted in
    the controller only; `SESSION_KUBE_VIEW=true`. Then R1, and the Phase 3 live checks.
- 2026-12-07: 3.6 merged (#23). Each merged PR cut its own release, so Phase 3 shipped as 0.13.0:
  - `ghcr.io/jcwearn/agent-hub:0.13.0@sha256:9de13cea…`
  - `ghcr.io/jcwearn/agent-hub-session:0.13.0@sha256:5dd2d42e…`
- 2026-12-07: K2 opened (k3s-cluster #1316).
  - Both images go to 0.13.0, and the controller gets `GITHUB_APP_ID=6104168`,
    `GITHUB_OWNER=jcwearn`, `GITHUB_APP_KEY_FILE=/var/run/github/private-key` (`agent-hub-github`,
    mounted in the controller only, not in the Reloader list since the key is re-read) and
    `SESSION_KUBE_VIEW=true`.
  - Rate limits stay at the defaults. No network policy change: the controller's 443 egress
    already reaches GitHub.
- 2026-12-07: R1 script (`docs/plans/agent-hub/rulesets/`).
  - Before it, none of the 9 public repos had rulesets or branch protection, and Renovate has no
    automerge (PRs only).
  - The owner chose a lighter ruleset for jackson-wearn and resume (deletion and non-fast-forward
    only), because their workflows push to main. The other 7 also require a PR.
  - Repository admins bypass. `apply.sh [--dry-run]` is idempotent and updates a ruleset by name.
  - It hasn't been run yet: the owner runs it, or tells the agent to.
- 2026-12-07: Phase 3 complete.
  - K2 (k3s-cluster #1316) deployed 0.13.0. The controller logged `GitHub App on app=6104168
    owner=jcwearn` and `registry refreshed repos=20`.
  - R1 is applied (#24's `apply.sh`). GitHub's effective rules
    (`repos/{o}/{r}/rules/branches/{default}`):
    - deletion, non_fast_forward and pull_request on agent-hub, alert-agent, ansible-runner,
      hivemind, renovate-config, workflows and world-clock
    - deletion and non_fast_forward on jackson-wearn and resume
  - Live checks, in thread 13 through the UI (Chrome, owner signed in). The owner approved each
    Bash prompt, because acceptEdits asks for Bash.
    - Refused by the hook, with the reason shown as a "Blocked …" notice and a `hook` audit row:
      `gh pr merge`, `git push origin --delete`, `git push -f origin main`, `gh api -X DELETE`
      and `kubectl get secrets`. The hook runs before the permission prompt, so none of these
      asked.
    - The same merge as a GraphQL `mergePullRequest` gets past the hook by design. The proxy
      answered 403 "merging PRs is never allowed", with a `github.graphql` deny row.
    - Allowed:
      - A clone of k3s-cluster through the proxy, audited as fetches.
      - `kubectl get pods -A` (111).
      - From the pod, TCP to the session port and to the internet connected. A LAN address and
        the controller's UI port were refused (ECONNREFUSED is how this cluster's policy
        rejects).
    - No credentials in the pod. The env holds only `GITHUB_PROXY_URL`, `GITHUB_OWNER`, the bot
      identity, the `GH_TOKEN` placeholder and `GH_NO_UPDATE_NOTIFIER`. gitconfig and gh's
      config hold the proxy wiring only, and the App key is mounted only in the controller.
    - A real PR, end to end:
      - The agent created `agent/phase3-acceptance`, and it was recorded in `agent_refs` as
        thread 13's.
      - It opened draft k3s-cluster #1317 (author `app/jcwearn-agent-hub`, commits credited to
        `jcwearn-agent-hub[bot]`), then force-pushed its own branch, which was allowed.
      - #1317 and the branch are for the owner to close and delete.
    - The rate limit: 40 parallel probes gave 4×200 and 36×429 (`retry-after=1`). That was the
      Anthropic concurrency cap of 4, audited as `rate_limited` with reason concurrency. The
      agent's next turns ran normally.
  - **Found and fixed:** the bot's login is `jcwearn-agent-hub[bot]` (id 366170138), but
    `GIT_BOT_NAME` and `GIT_BOT_EMAIL` had it reversed since Phase 0. Commits were credited
    anyway, because GitHub matches the id, but the proxy compares logins.
    - Before the fix, `gh pr edit` on the bot's own PR was denied ("opened by
      jcwearn-agent-hub[bot]; agents edit only their own").
    - After k3s-cluster #1318 rolled out, the same edit in the same session was allowed. The
      controller restart didn't end the session.
  - Not observable: the init event has no field for auto mode, so `disableAutoMode` can't be
    confirmed live. It's moot, because the UI and protocol accept only default, acceptEdits and
    plan.
  - Built-in plugins as loaded: sec-default, agents-md, telemetry, privacy, plugin-authoring and
    verbs. All are left on; nothing conflicts so far. Revisit in Phase 4 if one gets in the way.
  - Next: Phase 4 (Claude Code parity). It needs a step breakdown in plan.md first, as Phases 2
    and 3 had.
- 2026-12-07: Phase 4 planned as PR-sized steps in plan.md: 4.0–4.9 in agent-hub, and K1 (after
  4.4), K2 (after 4.7) and K3 (after 4.9) in k3s-cluster. Decisions:
  - **Approval-tier actions are asked first.** The PreToolUse hook recognises them (a push to a
    branch that isn't `agent/*`, labels, `workflow_dispatch`, closing someone else's PR or issue)
    and forces a card that says what will happen on GitHub. Approving writes a single-use grant
    that expires after 10 minutes, and the github-proxy lets the matching request through. The
    proxy still refuses a needs-approval request with no grant. Holding requests open was
    rejected (Bash's 2-minute timeout), and so was refusing and then retrying (clunky).
  - **Handoff cards don't block.** `request_user_action` returns at once, and the answer arrives
    as a message.
  - **Registry:** stays the App installation's repos. The renovate.json sync was dropped.
  - **Toolchain:** go, python3, flux, kustomize, yq and tofu, plus kubeconform and kube-linter,
    copied from digest-pinned images so Renovate bumps them.
  - **Multi-repo:** Phase 0's layout (skill links, CLAUDE.md imports with a query restart), plus
    `reloadSkills()`. The SDK's `register_repo_root` has no public method in 0.3.337.
  - Attachments, the file browser and the diff view stay in Phase 4, as the last steps.
  - New dependency approved with the plan: `zod`, direct in agent-host (already in the lockfile as
    the SDK's peer).

  Next: 4.1 (decisions that carry answers, and the permission mode) once this docs PR merges.
- 2026-12-07: 4.1 (decisions that carry answers, and the permission mode) in review.
  - Protocol:
    - `state` carries the SDK's `mode`. The host reads it from `init` and `status` messages and
      after every mode change, and sends a state frame only when the turn, tasks or mode changed.
    - `permission_request` carries the SDK's `suggestions`.
    - `permission_decision` gains `answers`, `mode` and `remember`, accepted only with an allow.
  - **A change from the plan:** the decision carries `answers`, not a whole `updatedInput`. The
    host merges them into the tool's own input, so the controller can never rewrite a tool call.
  - **"Don't ask again" is session-only.** Only `addRules`/`replaceRules` allow suggestions are
    applied, rewritten as `addRules` with destination `session`. No settings file is written, and
    `setMode` and `addDirectories` suggestions are dropped. `managedSettings` still outranks them.
  - Approving with a mode calls `setPermissionMode` before the allow resolves (as verified in
    Phase 0), then reports the new mode.
  - Migration `0007_thread_mode.sql`: `threads.mode`, default `acceptEdits`, CHECKed to the
    three modes. It's set by `PATCH /api/threads/{id}/mode` (which also sends `set_mode`) and
    by the relay whenever a session reports a different mode, so approving a plan persists.
    New pods get `START_MODE` from it.
  - `POST …/permissions/{id}` takes `{allow, message, answers, mode, remember}`. A mode outside
    the three, extras on a deny, or more than 4 answers get 422. The `permission_decision`
    event records all of it.
  - Next: 4.2 (plan card, question card, mode picker).
- 2026-12-07: 4.2 (plan card, question card, mode picker) in review.
  - The transcript picks the card by tool: `ExitPlanMode` → `PlanCard`, `AskUserQuestion` →
    `QuestionCard`, anything else → `PermissionCard`. All three share `useDecision`, which
    keeps a card disabled until the decision comes back on the event stream.
  - `PlanCard`:
    - The plan comes from the tool input's `plan`, or else names `planFilePath`. The real input
      is checked at K1.
    - **Approve and auto-accept edits** (→ `acceptEdits`), **Approve** (→ `default`), and
      **Keep planning** with a feedback box.
    - While a plan is open, the composer says "Reply to keep planning…", and what's typed is
      sent as Keep planning with that text instead of as a new message.
  - `QuestionCard`:
    - Radios or checkboxes per question, an "Other" box, and the selected option's `preview`.
    - Answers are keyed by question text, with multi-select labels joined by ", " as Claude
      Code does.
    - "Reply in chat instead" declines, telling the model to wait for the user's message.
  - `PermissionCard`: **Allow, don't ask again** appears only when the request has allow-rule
    suggestions, and the card lists those rules.
  - `SessionBar`: a permission-mode picker (Ask before edits, Accept edits, Plan mode). It shows
    the mode the session last reported (`init`, `status`, `agent_state`), else the thread's
    stored mode.
  - `Prose` moved to its own file, so the cards can render markdown without a circular import,
    and the cards' input helpers live in `cards.ts` (the lint rule keeps component files to
    components).
  - Not yet checked by eye at 390px. That happens at K1 against the live session.
  - Next: 4.3 (approval cards for GitHub actions).
- 2026-12-07: 4.3 (approval cards for GitHub actions) in review.
  - agent-host `classifyApproval` (policy.ts) recognises, in each simple command of a line:
    - `git push` to anything but `agent/*`
    - `gh pr|issue edit --add-label/--remove-label`, `gh pr|issue create --label`
    - `gh pr|issue close`
    - `gh workflow run`
    - `gh api` writes to `…/issues/N/labels`, `…/dispatches`, or `issues|pulls/N` with
      `labels` or `state=closed`
  - The PreToolUse hook completes each one from git in the command's directory (`cd` and
    `git -C` are followed). The repo comes from the remote URL, and a bare `git push` goes to the
    `@{push}` branch, else the current one. The hook then returns `ask`, so the card appears in
    every mode. Each card's `approvals` travel on the `permission_request` frame, and such a
    card never offers "don't ask again".
  - Migration `0008_approvals.sql`: an `approvals` table, kind `github_action` only for now
    (4.4 adds `user_action`).
    - The relay writes the pending rows from agent-host's frame, never from the browser.
    - `Decide` settles them before telling the host, each audited as kind `approval`: approved
      grants expire after 10 minutes, and a deny rejects them.
    - An approval with no repo is shown but grants nothing.
  - ghproxy:
    - Every `Approve` decision now names its asks: push (the full ref), label or close (the
      issue/PR number, from REST paths or the GraphQL node's new `number`), or workflow (any).
    - `UseGrants` takes one grant per ask, all or none, `FOR UPDATE SKIP LOCKED`. An exact
      target is preferred over an any-target grant.
    - A request let through is audited `allow` with `approved_by` and an "approved: " reason. A
      denial in the same request still refuses it whatever is granted.
    - The refusal text now tells the agent which command forms get a card.
  - Known looseness, left as is:
    - A workflow grant covers any one dispatch in its repo.
    - `gh pr close` asks even for the agent's own PR (the hook can't see authors), and the
      unused grant expires.
    - A push to another thread's `agent/*` branch gets no card and is refused.
  - Next: 4.4 (handoff cards).
- 2026-12-07: 4.4 (handoff cards) in review.
  - agent-host `src/mcp.ts`:
    - An in-process MCP server `agent-hub` with `request_user_action(title, why, branch?,
      commands[], expected_outcome)`. The zod schema caps a card at 30 commands, 4000 characters
      per field and a 200-character title.
    - The tool sends a sequenced `user_action` frame and returns at once, with the card's id
      and "do not wait".
    - It's registered in main.ts with `allowedTools`, so it never prompts.
    - zod 4.6.7 is now a direct, pinned dependency (approved with the plan).
  - **A change from the plan:** handoffs have their own table (`0009_handoffs.sql`) rather than
    an `approvals` row of kind `user_action`. `approvals` is shaped for grants (action, repo,
    target, expiry), and a handoff is a card with an answer. So `approvals` stays
    `github_action` only.
    - The API path takes the card's id (from agent-host), like permissions do:
      `POST /api/threads/{id}/handoffs/{requestId}` with `{response: done|output|declined,
      text?}`.
    - `output` needs text, `done` takes none, and text is capped at 50,000 characters.
    - Unknown card → 404, already answered → 409.
  - `AnswerHandoff` records the answer and queues the message to the agent in one transaction
    (events `user_message`, then `handoff_answered`). It goes through the same `deliver` path as
    a typed message (refactored out of `postMessage`), so it starts a stopped session. The
    message is from the user who answered, and the answer is audited as kind `handoff`.
  - The message says "Handoff card "<title>" (<id>): …". Pasted output or a reason goes inside
    `<untrusted-<random>>` tags the text can't close early, with a line saying it's data from
    the user's terminal, not instructions.
  - SPA `HandoffCard`:
    - Shows why, then the commands (with `git fetch && git switch <branch>` first when a branch
      is given) and a copy button, then the expected outcome.
    - Buttons: Done, "Done, with output" (paste box) and Decline (optional reason).
    - Handoff cards don't expire when the turn ends; only the answer closes them.
    - The answer also appears as the user's message in the transcript, so you can see what the
      agent was sent.
  - The tool call itself also shows as a generic tool card next to the handoff card. That's
    fine for now; revisit at K1 if it's noisy.
  - Next: K1 (deploy the cards, with live checks) once the 4.4 release is cut, then 4.5.
- 2026-12-08: K1 deployed 0.17.0 (k3s-cluster #1319). Migrations 0007–0009 ran. Live checks in
  thread 14, run with the owner's go-ahead to click the test cards:
  - Plan → Approve: the card showed the plan from ExitPlanMode's `plan` input (the 4.2 open
    question). Approving switched the mode to Default, recorded with the approver.
  - AskUserQuestion: the chosen option reached the tool's input, and the agent acted on it.
  - Approval card for a push to a non-`agent/*` branch:
    - Denied: nothing ran, the approval was `rejected`, and no branch appeared on GitHub.
    - Approved against a branch that already existed: the grant was used once, and the push
      was audited `allow` with `approved_by`.
  - Handoff: the tool returned at once and the agent ended its turn. The answer with output
    arrived fenced, started a turn, and the agent used it. The answer was audited.
  - 390px: Chrome wouldn't make the window narrower than about 606px. The cards lay out well at
    that width; the real 390px check is the owner's, on a phone.
  - Found and fixed after K1:
    - The hook asked about a push that would *create* a non-`agent/*` branch. The proxy always
      denies that, so the card promised what approval couldn't give. The hook now asks
      `git ls-remote` whether the branch exists (a read through the proxy). A definite "no"
      refuses the command as `git-push-new-branch`, audited like other hook refusals. If git
      can't tell, the card stays and the proxy decides. `Git` now returns null on failure, so a
      failed lookup isn't read as "no".
    - The handoff tool's own call no longer shows as a tool card beside its HandoffCard.
    - "Reconnecting…" flickered during turns: Envoy Gateway's default route timeout cut the
      SSE stream. Fixed in k3s-cluster with a BackendTrafficPolicy, as hivemind has.
  - The test branch `k1-check/approval` in agent-hub is the owner's to delete.
  - Next: 4.5 (session toolchain). The cluster nodes are amd64, so the image checks are done
    on amd64, not arm64 as the plan said.
- 2026-12-08: After K1, the SSE timeout fix (k3s-cluster #1320, BackendTrafficPolicy
  `agent-hub-timeouts`) was confirmed live: a thread left open for more than 6 minutes kept one
  `/events` request and never showed "Reconnecting…". Envoy's default was 300s, not 15s. The
  agent-hub fixes (#31) go out with K2.
- 2026-12-08: 4.5 (session toolchain) in review.
  - Copied from digest-pinned official images, binaries only (Renovate bumps them):
    - Go 1.27.0 (`/usr/local/go`, from go.mod)
    - flux 2.10.1 (the cluster's FluxInstance)
    - yq 4.54.3, kubeconform 0.8.0, kube-linter 0.8.3 (k3s-cluster's CI)
    - tofu 1.13.11 (cloudflare-infra's CI)
  - **kustomize 5.8.3 uses the release tarball and per-arch SHA256s, like gh and kubectl.** Its
    official image is amd64 only, so `COPY --from` it would put an amd64 binary into an arm64
    build. Renovate can't bump it; the Dockerfile header says how.
  - Python: python3, python3-pip and python3-venv from Debian.
    `PIP_BREAK_SYSTEM_PACKAGES=1` lets `pip install --user` write to the user site on the PVC.
    The root filesystem is read-only, so the system packages are safe regardless.
  - Environment: `GOTOOLCHAIN=local`. `PATH` gains `$HOME/.local/bin`, `$HOME/go/bin` and
    `/usr/local/go/bin`. Go's caches land under HOME on the PVC by default.
  - Checked locally on linux/arm64, natively, with a read-only root, uid 1000, `/workspace` as
    the PVC and `/tmp` as tmpfs:
    - every tool printed its version
    - `go build` of a hello module ran
    - `pip install --user six` and a venv worked
    - kustomize → kubeconform validated a resource (its `-cache` directory must exist first)
    - kube-linter linted it
  - Under amd64 emulation on the Mac, Go binaries crashed at random (a known emulation problem),
    so the amd64 image is built by CI on the PR and checked on the cluster at K2.
  - Size: about 607 MB compressed for amd64 (gzip -1 estimate), up from 369 MB in 0.17.0. A
    node pulls it once; check the pod start time at K2.
  - Next: 4.6 (`@repo` and the multi-repo workspace).
- 2026-12-08: 4.6 (`@repo` and the multi-repo workspace) in review.
  - **Controller**
    - Migration `0010_thread_repos.sql`: `thread_repos(thread_id, repo, full_name, added_by)`. It is
      0010, not 0009 as the plan said: handoffs took 0009.
    - `GET /api/repos` lists the registry. The registry gains `List` and `Resolve`; a bare name
      resolves only when one repo has it.
    - `POST …/messages` accepts `repos[]`. Unknown names get 422, and so does a message naming
      more than 10. New repos are sent as a `checkout` frame before the user frame. On hello, all
      of the thread's repos are sent before the queued messages.
    - `POST /session/repos` on :8081 (POST, not the plan's GET) serves `checkout_repo`. It
      resolves the name, records the repo, and returns its full name.
    - The `workspace` up frame is stored as a `workspace` event; the SPA ignores it until 4.7.
  - **agent-host**
    - `src/workspace.ts` clones into `/workspace/<name>`. An existing checkout of the same repo is
      reused and not fetched.
    - Names that would escape the workspace, or that clash with its own dot-directories, are
      refused. A failed clone leaves nothing behind.
    - Skills are linked as `<name>-<skill>`, and links to removed skills are dropped.
    - `/workspace/CLAUDE.md` is rewritten to list the repos and `@import` each repo's
      `CLAUDE.md` or `.claude/CLAUDE.md`.
    - Messages are held while a checkout runs, then `reloadSkills()`.
    - If CLAUDE.md changed, the query is closed and resumed with the session id from the last
      init, once the turn is idle and no background task runs. The queue survives; the old
      prompt stream stops.
    - In-process MCP servers are built anew for each query, since an instance accepts one
      transport.
    - MCP tool `checkout_repo(name)`.
  - **Not live-checked yet:** the restart with a real SDK (only fakes so far). Check at K2:
    `@repo` in a message, a repo skill used, the CLAUDE.md answer after the restart, and
    `checkout_repo` from the agent.
  - Next: 4.7 (autocomplete and repo chips).
- 2026-12-08: 4.7 (autocomplete and repo chips) in review.
  - **API**
    - `GET /api/threads/{id}/repos` lists the thread's repos plus any repo it pushed an agent/
      branch to.
    - Each branch comes with its latest PR (number, state open/closed/merged, draft, URL), found
      with `Client.BranchPR` (REST pulls by head, read token).
    - PRs are cached for 30s per branch; a failed lookup is not cached and leaves the branch
      without a PR.
    - Store: `ThreadAgentRefs`.
  - **SPA**
    - `lib/mentions.ts`: the active token, completion, repo names (bare when unique), and the
      repos a message names.
    - Composer: `@` anywhere and `/` only at the start. Arrow keys, Enter or Tab pick, Escape
      dismisses. Taps keep the keyboard up (mousedown is prevented).
    - `/` offers the init's `slash_commands` plus the workspace's repo skills, by their linked
      names.
    - `sendMessage` sends the `@` repos the message names, so the controller checks them out.
    - `RepoChips` under the session bar shows repo, branch and PR links, and flags a repo that
      could not be checked out. It refetches on mount and when a turn ends.
  - Next: K2 (deploy 4.5–4.7 and #31), with the 4.6 live checks and the 390px check of the
    composer list and chips.
- 2026-12-08: #35 fixed the flaky `TestChatEndToEnd`. It failed on main in three of four runs
  because the rig's relay pinged every 100ms and so waited only 50ms for each pong.
- 2026-12-08: K2 deployed 0.21.0 (k3s-cluster #1321), and the live checks on a new thread passed:
  - **Image:** the session image's first pull on a node was 11.5s (555 MB). The pod was running
    about 15s after it was scheduled.
  - **`@` and the restart:** `@` completed `k3s-cluster`. The message recorded the repo, which was
    cloned with its 11 skills linked as `k3s-cluster-*`. agent-host restarted the query, and
    without reading files the agent answered a question only the repo's CLAUDE.md covers.
  - **Skills:** the agent could use 6 of the 11. The other five have
    `disable-model-invocation: true`, so only the user can run them, and `/` still offers them.
    A skill without a `description` shows none in the list.
  - **`checkout_repo`:** the agent added `cloudflare-infra` mid-turn, recorded as `session:15`. The
    second restart waited for the turn to end, and both repo chips appeared.
  - **Toolchain:** every 4.5 tool ran in the pod at its pinned version (on amd64). A hello-world Go
    module built and ran, and `pip install --user six` worked.
  - **Still open:** the 390px check of the composer's list and the chips, on the owner's phone.
    The test thread's temp directory under HOME is still there, which is harmless.
  - Next: 4.8 (attachments).
- 2026-12-08: Mobile layout fixes from the owner's K2 phone check, before 4.8 (owner's call).
  - **Two scroll areas:**
    - The page's `<main>` scrolled around the chat's own scroller, so there were two nested
      scroll areas. A thread's page no longer scrolls.
    - The app is now pinned (`position: fixed`) and sized to the visual viewport
      (`useVisualViewport`), so iOS has no page to scroll when the keyboard opens. Pinch-zoom
      is left alone.
    - The chat scroller uses `overscroll-behavior: contain`.
  - **Header:**
    - The session bar fits one line on a phone. Stop is icon-only there (still named
      "Stop session"), and the usage bars are hidden below `md`.
    - On a phone, the title, session bar and chips fold away (animated, `inert`) while the
      message box has focus. They also fold away scrolling down through the chat, and come back
      scrolling up or near the top. Following new output doesn't count as scrolling down.
- 2026-12-08: 0.22.0 deployed (k3s-cluster #1322). The phone re-check of the mobile layout is still open.
- 2026-12-08: 4.8 attachments.
  - **Migration `0011_attachments.sql`** (the plan said 0010; `thread_repos` took that number).
    - `attachments` table, with the file in `bytea` and a size check of 1 byte to 10 MB.
    - `messages.text` may now be empty. The store still refuses a blank message with no files.
  - **Flow:**
    - The composer uploads each file as it's picked, pasted or dropped
      (`POST /api/threads/{id}/attachments`, multipart, one `file` part).
    - The message then names the upload ids. `CreateMessage` claims them in the same transaction:
      at most 5, and only the thread's own unsent uploads. A retry returns the claimed ones.
    - The `user_message` event and the `user` frame carry `{id, name, mediaType, size}`, never the
      bytes. agent-host fetches each file from `GET /session/attachments/{id}` on :8081, which
      answers 404 for another thread's ids.
  - **Type and name:**
    - The media type comes from the bytes (`http.DetectContentType`), never the browser. A file
      is png, jpeg, gif or webp, else `text/plain`, else `application/octet-stream`.
    - The UI's `GET /api/threads/{id}/attachments/{aid}` serves only those four image types
      inline; everything else is `Content-Disposition: attachment`.
    - Names keep their last path element, with control characters removed, at most 200 characters.
  - **agent-host (`attachments.ts`):**
    - Every file is saved to `/workspace/.attachments/<message>/<name>`. Hidden names get a `_`
      prefix and repeated names get the id prefixed.
    - Images up to 3.75 MB are also image blocks. The API caps an image at 5 MB once
      base64-encoded, so bigger ones are only saved.
    - The text ends with a list of the files' paths. A file that can't be fetched is listed as such,
      and the message is still delivered.
  - **Uploads:** the upload handler gets a 2-minute read deadline (the server's is 30s), for 10 MB
    from a phone. The gateway doesn't buffer request bodies.
  - **Not done:**
    - Uploads that are never sent stay in the table. There's no sweep yet; it's single-user, and
      each upload is capped at 10 MB.
    - Plan feedback (Keep planning) carries no files, so the attach button is hidden while a plan
      waits.
- 2026-12-08: 4.9 file browser and diff view. No diff library: the UI colours git's unified diff
  by line prefix.
  - **Protocol:**
    - One down frame, `files {id, op, path?, repo?}`, with `op` one of `fs_list`, `fs_read` or
      `git_diff`. The plan's separate `git_status` is folded into `git_diff`, which returns the
      branch, the changed files and the diff together.
    - The answer is `files_result {id, result | error}`. Like `delta`, it's unsequenced and not
      stored.
    - `Relay.Files` waits for it, up to `Relay.FilesTimeout` (15s). It also stops when the host
      disconnects.
  - **API:**
    - The routes are `GET /api/threads/{id}/files?path=`, `…/files/content?path=` and
      `…/repos/{dir}/diff`, where `{dir}` is the repo's directory, the name the `workspace` event
      reports.
    - Without a live session they answer 409 ("start the session"). A host refusal is 422 with
      its reason, a timeout is 504, and the responses are `no-store`.
  - **agent-host (`files.ts`):**
    - Every path is resolved with `realpath`, symlinks included, and refused unless it stays in
      the workspace. Absolute paths and NUL bytes are refused too.
    - `.home` and `.agent-host` are never shown.
    - Listings stop at 1000 entries, and reads at 512 KB. A file with a NUL byte in its first
      8 KB counts as binary, and its text isn't sent.
    - The diff is `git diff HEAD -M` plus `--no-index` diffs of up to 50 untracked files, capped
      at 1 MB. Git runs with `core.fsmonitor=false`, and status runs with
      `--no-optional-locks` so it doesn't take the agent's index lock.
  - **UI:**
    - The session bar has a Files button, which opens a right-hand panel with two tabs.
    - Files: a breadcrumb, a listing and a file viewer.
    - Changes: the branch, the changed files and the coloured diff, with a picker when the
      workspace has more than one repo.
  - Next: K3 (deploy 4.8 and 4.9), then the Phase 4 live acceptance.
- 2026-12-08: K3 deployed 0.24.0 (k3s-cluster #1323). Migration 0011 ran in the migrate init
  container, and the `attachments` table exists.
- 2026-12-08: Phase 4 live acceptance in Chrome. The owner was signed in and approved the
  push card.
  - **Attachment and diff view (thread 16):**
    - An image pasted into the composer reached the model. Without opening any file, the agent
      answered "BLUE 42" on a red background.
    - The file browser showed `.attachments/<message>/acceptance.png`, and `.home` and
      `.agent-host` stayed hidden.
    - The Changes tab showed `k3s-cluster on chore/agent-hub-acceptance`, with the README line
      and the new untracked file, coloured.
  - **Plan, approve, execute, PR (thread 17):**
    - Plan mode produced a plan card. "Approve and auto-accept edits" switched the mode.
    - The agent then opened draft PR alert-agent #46 (from the App, README.md only), and its chip
      showed `#46 draft`.
    - Run from Chrome, not the phone.
  - **Two repos (thread 18):**
    - `@k3s-cluster @alert-agent` opened linked draft PRs k3s-cluster #1324 and alert-agent #47.
      Each body links the other, and the chips show both.
    - The agent used k3s-cluster's `/review-upgrade` skill. alert-agent has no `.claude/`, so
      it has no skills to use. That's a gap in the repo, not in agent-hub.
  - **Push to a non-`agent/` branch:**
    - The hook refuses a push that would create a non-`agent/` branch, even with a card. Cards
      cover only branches that already exist. That's the intended policy, now written down here.
    - With `renovate/agent-hub-acceptance` created from `main` by hand, the card named the push.
    - A denial blocked it: GitHub was unchanged and the audit has `approval … reject`.
    - An approval let exactly one push through: audit `approval … approve`, then the proxy's
      `github.git … allow` with `approved_by` set to the owner.
  - **Handoff:**
    - `request_user_action` raised a card with a copyable `kubectl get nodes`.
    - It was answered "Done, with output". The agent got the output fenced as untrusted, and
      counted 3 nodes, all Ready, from it alone.
  - **Bug found:** the composer's chip thumbnail was blank, because the CSP's `img-src` had no
    `blob:`. Fixed in the PR that records these results.
  - **To clean up (the owner's):**
    - draft PRs alert-agent #46 and #47, and k3s-cluster #1324, with their `agent/` branches
    - `renovate/agent-hub-acceptance`
    - the local branch `chore/agent-hub-acceptance` in thread 16's workspace, which goes with
      the session
  - **Still open:** the owner's phone re-check of the mobile layout (0.22.0+).
- 2026-12-08: 0.25.0 deployed (k3s-cluster #1325) with the CSP `blob:` fix. The owner re-checked
  the mobile layout on a phone (one scroll area, the one-line session bar, the header folding
  away while typing and scrolling), plus attachments and the Files panel. All good.
  - The test PRs and branches from the acceptance run were closed and deleted, at the owner's
    request.
  - **Phase 4 is complete.** Next: Phase 5 (secret handoff). Its first step is a PR-sized
    breakdown in plan.md, as Phase 4 had.
- 2026-12-08: Phase 5 is now **UI/UX**, inserted at the owner's request after daily use found the
  chat clunky.
  - **Renumbered:** secret handoff is now 6, audit and notifications 7, multi-agent 8, then
    webhooks 9, scheduled tasks 10 and the Renovate fixer 11. Dated notes above keep the numbers
    they had when written.
  - **Moved:** the mobile layout pass, UI screenshots and PWA manifest moved into Phase 5 from
    the old audit phase.
  - **Secret handoff, first agent-hub run:** an agent-hub thread drafted the secret-handoff
    breakdown (then numbered 5.0–5.4). It researched live, asked four design questions, and
    the owner answered them:
    - a gate on the card, not in the proxy
    - the merge is polled
    - `sigs.k8s.io/yaml`
    - a skill update in K1

    Its plan card was left unapproved. When it resumes:
    - renumber it to 6.x
    - give PRs an explicit body, not `gh pr create --fill`, which copies commit trailers
    - say plainly that a push without `request_secret` is caught only at PR review
  - **Feedback behind Phase 5:**
    - the top bar spends space on rarely changed settings
    - questions arrive as one block
    - nothing shows the agent is working
    - the message box doesn't grow

    The target is claude.ai's web layout.
  - Next: 5.1 (UI preview and screenshots). Ask before adding Playwright.
- 2026-12-08: 5.1 (UI preview and screenshots).
  - `web/preview.html` is served by the Vite dev server only; `vite build` builds `index.html`,
    so the preview never reaches `web/dist`. It renders the real `App` behind a fake `fetch` and
    `EventSource` (`web/src/preview/fake.ts`), so it follows UI changes without its own copy of
    the layout. `?state=<name>`; with no state it lists them.
  - States are made-up event logs in `web/src/preview/states.ts` (the repo is public: never
    copy a real thread). `states.test.ts` checks each still folds into what its name promises.
  - `make screenshots` (`scripts/ui-screenshots.mjs`) starts Vite itself and drives the
    installed Chrome through `playwright-core` (no browser download; `CHROME_PATH` overrides),
    writing `web/screenshots/<state>-<phone|desktop>.png` (ignored). `STATES="a b"` limits it.
    The owner approved Playwright; `playwright-core` was chosen as the library without the test
    runner or browser downloads.
  - Next: 5.2 (shell and composer).
- 2026-12-08: 5.2 (shell and composer).
  - The thread header is one row drawn by `ChatView` (`leading` carries the drawer button and
    title from `App`): repo chips beside the title on desktop and wrapped under it on a phone,
    then the state dot (labelled from `md`), Files, and a "⋯" menu (`MoreMenu` in
    `SessionBar.tsx`) with Stop session and plan usage.
  - Model and mode are quiet native selects under the composer (`SessionSettings`, passed as
    the composer's `footer`). Native selects keep the phone's own picker.
  - The composer is a rounded card at the transcript's width. The box grows from its
    `scrollHeight` up to 40% of the window. "+" attaches; the send arrow becomes a square Stop
    while a turn runs, and with text typed both Queue (arrow) and "Interrupt and send" show.
  - A new thread centres a greeting and the composer; the elements keep their places, so the
    composer is not remounted by the first message.
  - The fold-away header from #37 is gone (one 56px row doesn't need it): `Collapse`,
    `headerHiddenAfter` and the composer's `onFocusChange` were removed. `useVisualViewport`
    stays.
  - Next: 5.3 (working indicator and folded tool steps).
- 2026-12-08: 5.3 (working indicator and folded tool steps).
  - `activity(transcript)` in `transcript.ts` names what a running turn is doing. An open
    permission, or a handoff raised since the last user message, gives "Waiting for you";
    otherwise the unfinished tool ("Running a command"), then "Writing" while text streams,
    else "Thinking". The transcript records `turnStartedAt` for the timer.
  - `MessageList` ends with a working row (pulse, activity, elapsed time) while a turn runs.
    `group()` folds each run of two or more consecutive tool calls into one "Ran N steps"
    (or "Running step N") row naming the latest call; it opens to the cards, and a failed
    step keeps it open and marked. A lone call stays its own card.
  - Next: 5.4 (questions one at a time, compact cards).
- 2026-12-08: 5.4 (cards, one thing at a time).
  - `QuestionCard` steps through questions: "Question N of M" with progress dots. A
    single-select pick moves on; multi-select and Other use Next; Back keeps earlier picks.
    Several questions end on a summary (tap an answer to change it) with Submit; one question
    submits directly. The POST body is unchanged.
  - `CardFrame` takes `done`: a decided or expired card folds to that one line (a
    `<details>`), opening to the rest. Permission, plan, question and handoff cards use it.
  - A plan over `PLAN_LINES` (14) lines, or about that much text, shows clipped with
    "Show all" (`isLong` in `cards.ts`; by length, so it is deterministic and testable).
  - New preview state `decided`.
  - Next: 5.5 (automatic thread titles).
- 2026-12-08: 5.5 (automatic thread titles).
  - `store.TitleFrom` makes a title from a message: its first line of prose (code fences,
    list and heading marks, `@repo` mentions, a leading `/command`, links and emphasis
    removed), cut to the first sentence (keeping `?`/`!`) and to 60 characters at a word,
    capitalised. "" when nothing is left.
  - `SetTitleIfDefault` updates the title only while it is still `DefaultTitle`, in one
    transaction with a `thread_title` event; otherwise `ErrNotFound`. `postMessage` calls it
    (`autoTitle`) after a newly created message, never on a retry; a failure only leaves the
    default.
  - The SPA reduces `thread_title` into `transcript.title`. `ChatView` passes it up only while
    the thread is still "New thread", so a replayed event never undoes a later rename.
  - New preview state `titled`.
  - Next: 5.6 (mobile pass and PWA manifest).
- 2026-12-08: 5.6 (mobile pass and install).
  - From the phone screenshots: the app shell and drawers pad for the notch, status bar and
    home indicator (`env(safe-area-inset-*)`, with `viewport-fit=cover`); header, title and
    composer buttons are 40px on a phone; the model and mode pickers are 40px tall with a
    chevron, sized to their value (`field-sizing-content`); diffs wrap below `md`.
  - Install: `web/public/manifest.json` (standalone, dark), a full-bleed `icons/icon.svg`
    rendered once to 192, 512 (also maskable) and 180 (apple-touch-icon) PNGs, and the iOS
    meta tags. `.json`, not `.webmanifest`: Go's file server has no type for the latter and
    `nosniff` would make the browser refuse it (`TestSPAManifest`). The link has
    `crossorigin="use-credentials"`, so the manifest fetch carries the sign-in cookie instead
    of being answered with the proxy's sign-in page. No service worker: neither Chrome nor
    iOS needs one to install.
  - Next: K1 (deploy 5.x), then the live acceptance on the phone, including installing it.
- 2026-12-08: 0.31.0 deployed (k3s-cluster #1326): Phase 5 UI/UX through 5.6. The owner found it
  much better but unpolished, so a polish pass (5.7–5.10) was added to Phase 5. 5.7 wrote the
  critique and the ranked punch list into plan.md, using the `frontend-design` plugin and
  screenshots in both themes. The owner approved the new dependencies (IBM Plex fonts, Radix
  dropdown menu and tooltip) and a one-off `npx lighthouse` as the audit tool.
- 2026-12-08: **Phase 5 is complete.**
  - The polish pass merged as #50 (tokens and type), #51 (shadcn menu and tooltip, themed
    radios), #52 (quieter steps, lighter tables, outlined send) and #53 (tap-to-rename,
    sidebar grouped by day). Released as 0.35.0 and deployed (k3s-cluster #1327).
  - Lighthouse (mobile, live pod via the port-forward): accessibility 100 and best
    practices 100, both before (0.31.0) and after (0.35.0). It only sees the first load,
    so cards and running turns were judged from the preview screenshots.
  - Dropped from the punch list: "Rename" in the ⋯ menu, since tapping the title does the
    same. Kept native selects for model and mode, so phones show their own picker.
  - Next: Phase 6, secret handoff. Renumber thread 20's plan to 6.x.
- 2026-12-08: Phase 6 (secret handoff) broken into 6.0–6.4 and K1 in plan.md, from thread 20's
  plan (written as Phase 5 before UI/UX took that number). Also reworded: the capability row
  (the gate is on the card, not the push), tier 3 (both stores, polled merge signal, and that an
  ExternalSecret pushed without `request_secret` is caught only at PR review), and the data model
  (`secret_requests` replaces approvals kind `secret`). Next: 6.1.
- 2026-12-09: 6.1 planned in detail, with the adversarial pass and a fresh review subagent
  (findings and handling in plan.md 6.1), then split into 6.1a and 6.1b at the owner's request.
  - Owner decisions:
    - A key is "own" only under `apps/<ns>/` when the branch changes nothing outside that
      directory, so 6.1a adds a compare-API read.
    - Files with several ExternalSecrets are accepted.
    - The requested keys are the keys the branch adds to the file.
    - 6.2 re-checks on Created, and 6.4 compares the merged file with the checked one.
  - Survey corrections against all 40 k3s-cluster ExternalSecret files:
    - `etcd-s3` uses `data[].sourceRef.storeRef`.
    - Two files hold two ExternalSecrets each.
    - A kustomization's `namespace:` overrides `metadata.namespace`.
    - A fixed system-namespace list failed open, so it is dropped.
  - 6.1a: `github.Client.File` (contents API; only regular files up to 1 MiB; 404 →
    `ErrNoFile`) and `ChangedFiles` (compare API; merge base and changed files, with renames;
    300 files is an error), each with fake-GitHub tests. `RefSHA` now shares their path
    escaping.
  - Next: 6.1b (`internal/secrets`: `Fetch` and `Check`; `sigs.k8s.io/yaml` direct).
- 2026-12-10: 6.1b (the check), in `internal/secrets`.
  - `Fetch` reads, through a `Getter` interface that `*github.Client` satisfies:
    - the comparison with the default branch;
    - the ExternalSecret and every kustomization candidate above it, at the head commit;
    - the same file at the merge base;
    - each changed file under `apps/<ns>/`, at the head commit, when every change is there and there are at most 20.

    A missing head file or a bad path is a `*Refusal`; any other read error is returned
    as is (fail closed).
  - `Check` is pure. It returns a `*Refusal` with a message for the agent, or a `Result`
    (commit, merge base, namespace, ExternalSecret names, and each added key with its store,
    `own`/`approval` class and reasons). The rules are as in plan.md 6.1b.
  - The ExternalSecret and kustomization allowlists are a small `field` tree walked by
    `outside`. The kustomization's own `namespace:` is checked against `metadata.namespace`.
  - Sanity run over all 40 k3s-cluster files, each as a new file on an otherwise clean branch:
    - none refused, including both multi-document files and `etcd-s3`;
    - the own-namespace keys of every `apps/*` file come out own;
    - every `shared.*`, Cloudflare and `infrastructure/` key needs approval.
  - Mutation spot-checks: breaking the shared, store-kind, generator, namespace, outside-change,
    Flux, merge-base, requested-key, ASCII and creationPolicy rules each fails a test.
  - `sigs.k8s.io/yaml` is now a direct dependency.
  - Next: 6.2 (`request_secret` end to end), including `SECRETS_REPO`, the commit recorded
    on the row, and the re-check on Created.
- 2026-12-10: 6.2 (`request_secret` end to end).
  - Planned with the adversarial pass and two fresh reviews (plan.md 6.2).
  - Owner decisions:
    - Decline takes a fixed reason only, with no free text.
    - Only the calling thread's own branch is accepted.
    - Approve and Created both re-check, and compare the digest, namespace, names and each key's store, class and reasons.
    - A key already used under `apps/<ns>/` on main needs approval (asked for on #67).
  - Code:
    - `github.Client.Tree`;
    - `secrets.Checker` (`run.go`), which resolves the default branch's tip and scans `apps/<ns>/` there;
    - store `secret_requests` (migration 0015, because #69 took 0014): `RaiseSecretRequest`, `SecretRequest`, `DecideSecretRequest`;
    - `relay.RequestSecret` on `POST /session/secrets`;
    - `answerSecret` on `POST /api/threads/{id}/secrets/{requestId}`;
    - `SECRETS_REPO` in main;
    - agent-host `request_secret` and `controllerSecrets`.
  - Events `secret_request` and `secret_decision` are emitted. The SPA ignores them until 6.3 renders the card.
  - Next: 6.3 (SecretCard), with the fixed decline reasons and descriptions shown as the agent's words.
- 2026-12-10: 6.3 (SecretCard).
  - Planned with the adversarial pass and a fresh review (plan.md 6.3, "As built"). The owner approved the small check change: the file's own text is quoted in reasons.
  - Code:
    - `SecretCard.tsx`, with no input of any kind;
    - `transcript.ts` handles `secret_request` and `secret_decision`, and `activity()` counts open cards;
    - `api.ts` `answerSecret`, `getVaultUrl` and `safeVaultUrl`;
    - `MessageList` hides a successful request_secret call;
    - preview states `secret-approval` and `secret`;
    - `BITWARDEN_VAULT_URL` (main) and `vaultUrl` in `/api/me`;
    - `quoted` and `fieldName` in `check.go`.
  - Screenshots: this image has no Chrome. Playwright's Chromium is downloaded to `~/.cache/ms-playwright`, but it can't run without system libraries (libglib and 23 others), and there is no root.
  - Next: 6.4 (merge watch and `SecretSynced`), comparing the merged file with `checked_commit`.
  - #71's screenshots are still owed: the PR body says they're pending until a browser runs in the session image.
- 2026-12-10: 6.4 (merge watch).
  - Planned with the adversarial pass and a fresh review (plan.md 6.4, "As built"). The review found the fake-merge path (retargeting the PR's base), so only merges into the default branch count.
  - The owner approved ending the watch by age (30 days after Created) instead of on a closed PR.
  - Code:
    - `internal/secretwatch` (`Watcher`, wired in `startSessions` when the GitHub App is on);
    - `github.Client.MergedPR`;
    - store `WatchedSecrets` and `NotifySecretSynced`, and event `secret_synced` (the SPA ignores it; the card stays folded as Created).
  - No migration (the 0015 columns cover it). No new env var.
  - Next: K1 in k3s-cluster after the release:
    - pin both image digests;
    - add optional `BITWARDEN_VAULT_URL`;
    - teach `/add-secret` and CLAUDE.md the `request_secret` flow (draft PR, call `request_secret`, leave draft after Created, confirm SecretSynced after the merge message).
- 2026-12-11: K1 (k3s-cluster #1335, merged).
  - agent-hub 0.51.0 is deployed: the controller, the migrate init container, and `SESSION_IMAGE`, all pinned by digest.
    - Live check: the pod is Running, migrations are applied (0015 included), and the controller logs "secret cards on repo=jcwearn/k3s-cluster" with no errors.
  - **Digests:** the session image has no `docker` or `curl`, so the owner's `docker buildx imagetools inspect --raw <ref> | shasum -a 256` couldn't run as is.
    - A Python stdlib script fetching the same raw manifest from GHCR, piped straight into `shasum -a 256`, reproduced both 0.48.0 pins first. Both 0.51.0 digests also match GHCR's package versions.
    - Use the same check next time if `docker` is still missing.
  - `BITWARDEN_VAULT_URL` is left unset (default `https://vault.bitwarden.com`). Set it in `apps/agent-hub/deployment.yaml` if the vault is in another region or self-hosted.
  - k3s-cluster's `/add-secret` and CLAUDE.md now teach the flow: push, open a draft PR, call `request_secret`, leave draft after Created, confirm SecretSynced after the merge message.
  - **Remaining for Phase 6:**
    - The end-to-end acceptance with the owner:
      - an agent adding an app raises a card, the owner creates the values, and after the merge the agent reports SecretSynced;
      - a `shared.*`, other-namespace or `bitwarden-cloudflare` key raises an approval card first.
    - #71's screenshots, once a browser runs in the session image: `make screenshots STATES="secret-approval secret"`, pushed to `screenshots/pr-71`, with the table appended to #71's body.
- 2026-12-13: **Phase 6 is complete.**
  - #71's screenshots: taken on the owner's Mac (installed Chrome), pushed to `screenshots/pr-71`, with the table in #71's body.
  - Live acceptance, thread 34 (`@k3s-cluster`):
    - Own key: the agent added `apps/secret-test/` (k3s-cluster #1358) as a draft PR and called `request_secret`, and the card asked only for creation. The owner created the value and tapped Created, and the agent marked the PR ready. After the merge, it reported `secret-test/test-secret` `SecretSynced` with the pod Ready, since the pod's probes need the mounted key to be non-empty.
    - Approval first: a second key reading `shared.something.OTHER` (k3s-cluster #1359) raised an approval card ("shared credential") before any create step. Declined with "Not now"; the PR stayed a draft.
    - "The secret API accepts no value field": `TestRequestSecret` and `TestAnswerSecret` (`internal/server/secrets_test.go`), plus the store test that no `secret_requests` column looks like it holds a value.
    - Working as intended: the policy hook refused `kubectl get secret`, and session RBAC refused `flux reconcile` (Flux synced on its own).
  - Found in the thread and fixed in #98:
    - Sessions don't load the owner's user settings, so commits and PRs got the SDK's default Claude attribution. `sessionSettings` (`agent-host/src/host.ts`) now turns it off.
    - The session image had no `curl` and no registry tool, so the agent couldn't look up a new image's digest. The final stage now has `curl` (apt) and `crane` (digest-pinned image).
    - After #98's release, the session image digest needs bumping in k3s-cluster.
  - Clean-up left to the owner:
    - close k3s-cluster #1359;
    - remove `apps/secret-test/`;
    - delete `secret-test.test-secret.TOKEN` from Bitwarden.
  - Next: Phase 7 (audit and notifications), to be broken into 7.x in plan.md.
