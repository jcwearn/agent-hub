# Plan: Remote agent workbench (working name `agent-hub`, host `agents.${DOMAIN}`)

## Context
medic (alert-agent) proved the core loop: a Go controller on k3s runs headless Claude Code with a long-lived `CLAUDE_CODE_OAUTH_TOKEN`, streams stream-json to a chat UI, and resumes sessions. It is single-purpose, though: one run at a time across the whole system, a cold Job per turn, no Bash, no interrupt or plan mode, and a basic floating chat panel.

The goal is a personal, claude.ai-style workbench for the 19 Renovate-tracked `jcwearn/*` repos. It should have:
- many concurrent threads, each with its own full-featured sandbox (files, shell, scripts)
- the Claude Code workflow: plan, approve or discuss, execute; interrupts, permission prompts, shared and repo skills
- `@repo` mentions
- multi-agent orchestration
- reviewable audit logs
- a UI that works well on mobile
- hard guarantees that it cannot do destructive things (merge PRs, delete branches or repos, change settings)

Automations (webhooks and schedules) come in later phases.

Decisions made: **new repo** (medic stays as is) · **React + TS SPA** · **NFS PVC per thread** · **read-only cluster view** for sandboxes.

Earlier attempts to mine for ideas: `agent-orchestrator` (plan/approve state machine, React dashboard, Coder-based) and `agent-operator` (CRD pipeline). Neither will be revived.

## Architecture

```
Browser (React SPA / PWA) ──SSE down, POST up──> controller (Go, 1 replica)
                                                   │  Postgres (CNPG): threads, events, approvals, audit
                                                   │  k8s API: create/stop session pods + PVCs
                                                   │  github-proxy: policy-enforcing GitHub API + git smart-HTTP
                                                   │  anthropic credential proxy (per-session tokens; the OAuth token stays here)
session pod (1 per thread) ──outbound WebSocket──> controller
  agent-host (TS, Claude Agent SDK) + devbox toolchain, /workspace on PVC
```

- **controller (Go)**, which reuses or adapts code from medic:
  - `internal/github` (App JWT, narrowed installation tokens)
  - `internal/store` patterns (pgx, embedded migrations, embedded-postgres tests)
  - the hardened Job/pod spec and env allowlist from `internal/dispatch/job.go` and `internal/runner/claude.go`
  - the approvals model, the per-run hashed bearer tokens, `untrusted()` fencing, and auth/usage-limit failure detection (`failureReason`)
  - the SSE `Last-Event-ID` replay from `internal/controller/chat.go`
  - Unlike medic, events are pushed to SSE subscribers through an in-process pub/sub (Postgres is the record), not polled every second.
- **agent-host (TypeScript, `@anthropic-ai/claude-agent-sdk`)** runs inside each session pod. The SDK gives us:
  - streaming input
  - `interrupt()`
  - `permissionMode: 'plan'` and `setPermissionMode()`
  - `canUseTool`, which drives the UI's permission prompts and plan approval
  - hooks, `settingSources: ['user','project']` for skills, `includePartialMessages` for token streaming, and custom MCP tools
  - `AskUserQuestion` through `canUseTool` too: the answers go back as `allow` with `updatedInput.answers`, keyed by question text
  - background-task events (`task_started`, `task_notification`, `background_tasks_changed`) and `stopTask`
  - `rate_limit_event`, which carries the subscription's five-hour and seven-day utilization

  Behaviour the hub has to design for (all seen in Phase 0, `spike-findings.md`):
  - A message sent during a turn joins that turn at the next tool boundary. The UI shows it as queued until delivered and offers "interrupt and send".
  - Long commands become background tasks that outlive their turn and ignore Interrupt, and a finished task makes the agent start a turn on its own. The UI needs a running-tasks panel with Stop, and must handle turns nobody sent.
  - `init` arrives on every turn with the current mode, skills and commands; treat it as the session's state snapshot.
  - `total_cost_usd` is a cumulative list price. Show tokens and the `rate_limit_event` utilization instead, and pause automations near the limit.

  agent-host relays SDK messages to the controller and receives user messages, interrupts and approval decisions back. The pod dials out, so it needs no inbound ports.
- **Session pods**, one per thread:
  - Created on the first message. Stopped after about 15 minutes idle. Resumed on the next message, with the PVC still holding the checkouts and `~/.claude` session files.
  - Per-thread NFS PVC on a **dedicated StorageClass `truenas-nfs-sandbox`**, backed by its own TrueNAS dataset `k8s-nfs-sandbox` with a refquota and at most a short snapshot tier (e.g. 24h hourly, like `k8s-nfs-monitoring`).
    - #1226 made `onDelete: delete` the default for every class, so deleting a PVC now removes its directory. That part of the default class works as is.
    - The problem with the default `k8s-nfs` dataset is its 8-week weekly snapshot tier. Workspaces are high-churn scratch space (clones, `node_modules`, build output), so deleted workspaces would keep holding space in snapshots for up to 8 weeks.
    - The quota stops runaway agents from filling the shared pool.
    - Anything worth keeping is pushed to git, and transcripts live in Postgres, so a short snapshot tier is enough.
    - The export squashes every user to root/root, like `k8s-nfs`, so files in the pod show as owned by uid 0. git refuses such repos as "dubious ownership" (Phase 0), so the session gitconfig sets `safe.directory '*'`. Mapping to a uid-1000 user was rejected: it needs a TrueNAS user and group and a chowned dataset root, all to fix what that one git setting fixes (truenas-infra #51).
  - PVCs are garbage-collected 30 days after a thread is archived or goes idle. Deleting a PVC is a controller action and is recorded in the audit log.
  - Cap on concurrently active pods (default 10). At the cap, the longest-idle session with no running turn or background task is stopped; if all are busy, the message is refused with an "all sessions busy" state. Requests about 250m/512Mi, limits about 2 CPU/4Gi (overcommitted on purpose). Spread across the 3 nodes.
  - PSS `restricted`.
  - agent-host runs under `tini` as PID 1: Node doesn't reap, so killed tool processes otherwise stay zombies.
  - git config: the session's gitconfig sets `safe.directory '*'` (root-squashed NFS, above) and the GitHub App's bot name and noreply address. Without one, commits fail, and agent-config's rules stop the agent from inventing one.
- **devbox image**: git, gh, node, go, python, jq, yq, kubectl, flux, kustomize and tofu. No sops: k3s-cluster keeps no secrets in git (Bitwarden + External Secrets since December 2026), and the two repos that still use SOPS (homeassistant-config, udm-pro) are decrypted only on my machine and in their own CI. Versions pinned and digest-pinned, bumped by Renovate. Pods cannot run Docker builds (no privileged mode); CI handles images.
- **Skills and config**:
  - At pod start, `jcwearn/agent-config` is cloned into `~/.claude` (rules, skills, settings) at main HEAD.
  - Repo skills come from each checkout's `.claude/` via project setting sources.
  - The UI autocompletes `/commands` from the SDK init message's slash-command list, except repo skills (see multi-repo below).
  - agent-config's `settings.json` applies (model, env, deny rules, empty attribution). The hub's own policy outranks it in two SDK tiers. `managedSettings` holds the deny rules: it keeps only restrictive keys and drops anything that would widen policy. The flag-tier `settings` option drops agent-config's `autoMode` block (written for another repo) and disables builtin plugins the hub doesn't need (e.g. telemetry). The permission mode comes from the UI, and the model is pinned per thread through the `model` option.
- **Repo registry**: the repos the GitHub App is installed on (`GET /installation/repositories`, refreshed every 10 minutes). The App is installed on the Renovate repos, so no separate sync from renovate.json is needed (decided 2026-12-07).
  - An `@repo` in the UI clones that repo into `/workspace/<repo>` before the turn.
  - In generic chats, the agent has an MCP tool `checkout_repo(name)`, limited to the registry.
- **Multi-repo threads** are first-class in a single session, with no multi-agent setup needed.
  - The agent's cwd is `/workspace`, and each repo is checked out at `/workspace/<repo>`.
  - Repos can be added several ways: multiple `@repo` mentions, mentions added mid-thread, or the agent calling `checkout_repo` when it decides it needs another one.
  - The SDK does not discover nested repos' CLAUDE.md or skills (Phase 0: reading, editing and `cd` inside them loaded nothing). So when a repo is checked out, agent-host:
    - symlinks each of its `.claude/skills/*` into `/workspace/.claude/skills/<repo>-<skill>`. The running session picks these up on the next turn (`commands_changed`), and the Skill tool invokes them by that directory name. The SDK's command list still shows the SKILL.md frontmatter name, so the UI builds repo-skill autocomplete from the directory names itself.
    - adds `@<repo>/CLAUDE.md` to the generated `/workspace/CLAUDE.md`. Imports load only at session start, so adding a repo mid-thread restarts the SDK query with `resume`: a few seconds, no pod restart.
  - Branches and PRs are tracked per repo: `threads` ↔ `thread_repos(repo, branch, pr_number)`. The thread header shows repo chips with each repo's branch and PR status.
  - The github-proxy policy applies per repo, so an agent branch in repo A grants nothing in repo B.
  - Multi-agent (Phase 8) is for *parallelism*, not for spanning repos.
- **Auth**:
  - UI: Pocket ID OIDC through an Envoy `SecurityPolicy` (copy `apps/alert-agent/securitypolicy.yaml`), plus `X-Auth-Email` checked against an allowlist in the app, which fails closed. Add CSRF/cross-origin protection and a strict CSP, as medic does.
  - Pod → controller: per-session bearer token, stored hashed.
- **Notifications**: ntfy push when a turn finishes, a plan or permission needs approval, or a run errors. Each push deep-links to the thread.

## Capability policy (what agents can and cannot do)

Enforcement is layered. The platform layers are the security boundary; Claude Code permission rules are only UX and a second line of defense.
1. **Credential isolation**: no GitHub token in the pod. `git` and `gh` go through **github-proxy**, by way of a forwarder in agent-host: git uses it as the HTTP proxy for the owner's repos, and gh uses its unix socket (see Phase 3). The proxy holds the App credentials and checks every REST method+path, every GraphQL mutation name, and the ref updates in each git push. Every decision is written to the audit log.
2. **GitHub App permissions**: contents, pull_requests, issues and workflows write; actions read/write for re-runs; checks read. No administration, secrets or members permissions.
3. **Repo rulesets as a backstop**: default branches require a PR and block force-push and deletion. Agents cannot bypass them. GitHub Free allows rulesets (and branch protection) only on public repos, so only the public registry repos have one; on the private repos, layers 1 and 2 are the only guards.
4. **Claude Code settings** in the pod: deny rules (in the SDK's `managedSettings`, which accepts only restrictive keys) and a PreToolUse hook refuse `gh pr merge`, `git push --force` to non-agent branches, `gh repo delete`, `gh api -X DELETE`, `kubectl get secret` and `helm get values|manifest` (the ServiceAccount cannot read Secrets anyway, and Helm keeps rendered Secrets in its release Secrets). This gives fast, clear refusals before a call reaches the proxy.
5. **k8s**: PSS restricted; the ServiceAccount has only `view` and read-only CRDs, with no Secrets access. NetworkPolicy egress allows DNS, the controller, the API server and 443 to the internet; RFC1918, CGNAT and link-local ranges are blocked, so the pod cannot reach LAN services.
6. **Anthropic token: credential proxy in the controller** (decided in Phase 0). The OAuth token is mounted only into the controller. Session pods get `ANTHROPIC_BASE_URL` pointing at the controller and, as `ANTHROPIC_AUTH_TOKEN`, a per-session bearer token (stored hashed). The proxy swaps it for the OAuth token, adds the `oauth-2025-04-20` beta, allows only `/v1/messages`, `count_tokens` and the CLI's `HEAD /api/hello`, and logs method, path and status only. Mounting the token in the pod was rejected: the SDK keeps it out of tool env vars, but Bash runs as the same user and can read whatever the CLI reads. Residual risk: a compromised agent can spend quota through its session token until the session stops or the token is revoked, but never sees the OAuth token. Rotation: edit the value in Bitwarden and force-sync the ExternalSecret (medic's path), with a token-age metric.

| Allowed autonomously | Needs in-UI approval | Always denied |
|---|---|---|
| Read, write and edit files in /workspace; run any shell command or script; install packages | Push to a branch the agent didn't create (e.g. a `renovate/*` branch; an automation can be pre-approved later) | Merge PRs (REST merge, GraphQL `mergePullRequest` / `enablePullRequestAutoMerge`, merge queue) |
| Commit; push to `agent/*` branches it created (force-push only there) | `workflow_dispatch` / triggering deploy-ish workflows | Approve PRs (review event APPROVE) |
| Open PRs, edit its own PRs, comment on PRs and issues, open issues | Close a PR or issue it didn't open | Push to default or protected branches; delete branches, tags or refs |
| Read CI logs; re-run failed jobs | Add or remove labels (labels can drive release workflows), except adding a release label (`release:skip`, `patch`, `minor` or `major`) to the agent's own PR or issue, which is allowed: it takes effect only when I merge | Delete or transfer repos; change settings, rulesets, collaborators, secrets, webhooks, deploy keys or Actions config |
| WebFetch, WebSearch; `kubectl get/logs/describe` (read-only) | | Create releases or tags; delete issues, comments or packages |
| `checkout_repo` within the registry | A secret card for an ExternalSecret that reads a key outside its own `<namespace>.` prefix (`shared.*`, another namespace's key) or from `bitwarden-cloudflare`: the card is an approval first (see below). The push itself is not gated; PR review is the real gate | Any repo outside the registry; any write to the cluster; any Bitwarden access (no machine-account token reaches the sandbox); decrypting the SOPS files left in homeassistant-config and udm-pro (no private key exists anywhere it can reach) |

## Human-in-the-loop: approvals, handoffs, secrets

Every "the agent needs me" moment falls into one of three tiers. Each appears as an inline card in the thread, raises an ntfy push (Phase 7), and is written to the audit log.

1. **Approve.** This covers the "Needs in-UI approval" column of the capability table. It is asked *before* the command runs (decided 2026-12-07):
   - agent-host's PreToolUse hook recognises the action (a push to a branch that isn't `agent/*`, labels, `workflow_dispatch`, closing someone else's PR or issue) and forces a permission card that says what will happen on GitHub, e.g. "push to `renovate/x` in k3s-cluster".
   - Approving records a short-lived, single-use grant for exactly that action in the controller, and the github-proxy lets the matching request through. Denying means the command never runs.
   - The proxy stays the boundary: a request it would need approval for, with no matching grant (something the hook didn't recognise), is refused with "needs approval" and audited as `needs_approval`.
2. **Handoff.** The agent asks me to run something it cannot or should not run, such as `tofu apply`, `ansible-playbook` against the LAN, a destructive `kubectl`, or anything needing credentials that live only on my machine.
   - MCP tool `request_user_action(title, why, branch?, commands[], expected_outcome)`. It returns at once with the card's id, so a long wait neither hits a timeout nor keeps the pod busy. My answer reaches the agent as a message, which starts a turn and resumes a stopped session.
   - The card shows copyable commands (with `git fetch && git switch <branch>` prepended when a branch is given) and three responses: **Done**, **Done, here's the output** (paste box, fed back to the agent as untrusted data), and **Declined + reason**.
   - This is also the universal fallback when a tier-3 request below doesn't fit.
3. **Secret handoff: values never pass through agent-hub.** Secrets live in Bitwarden Secrets Manager and External Secrets Operator syncs them into the cluster through a read-only machine account. I set every value in the Bitwarden web UI, as with `/add-secret` today. No write-capable Bitwarden token exists in agent-hub, so there is nothing for a compromised controller or sandbox to misuse.
   - The agent writes the ExternalSecret on its branch, following k3s-cluster's `/add-secret` (names `<namespace>.<secret>.<key>`, or an existing `shared.<name>.<key>`), and opens the PR as a draft.
   - MCP tool `request_secret(repo, branch, externalsecret_path, keys[{bitwarden_name, description, kind: entered|random}])`. The controller reads the ExternalSecret from the branch and refuses the card unless the keys match the `remoteRef`s the branch adds and the store is `bitwarden` or `bitwarden-cloudflare`. A key is *own* only when the file is `apps/<ns>/…` in namespace `<ns>`, the key has the `<ns>.` prefix, and the branch changes nothing outside `apps/<ns>/`. Any other key (`shared.*`, another prefix, `bitwarden-cloudflare`, anything under `infrastructure/`, or a branch that touches other files) turns the card into an approval first: Created and Declined appear only after I approve.
   - An agent that pushes an ExternalSecret without calling `request_secret` raises no card. That is caught only at my PR review, which is why `/add-secret` tells agents to call it.
   - The card shows the project (`k3s-cluster`), each Bitwarden name with a copy button, what the value is, a link to the vault, and for `random` keys the local command `openssl rand -hex 32 | tr -d '\n' | pbcopy`. It has no input field, and the API rejects any value field. Responses: **Created**, **Declined + reason**.
   - After **Created** the PR can leave draft. The controller polls the PR (about once a minute); on merge it queues a message that starts a turn. ESO syncs a new ExternalSecret on creation, so the agent confirms `SecretSynced` with its read-only `kubectl` and reports it in the thread. A changed value needs a force-sync, which is a write to the cluster, so that is a handoff card with the `kubectl annotate ... force-sync` command.
   - The audit log records repo, branch, ExternalSecret path, Bitwarden names and the decision.
   - **Why the cross-namespace row in the approval tier:** `ClusterSecretStore/bitwarden` has no namespace conditions, so any merged ExternalSecret can copy any cluster credential into any namespace. My PR review is the real gate; the approval card makes the risky reference impossible to miss.
   - **Other secret kinds** are handoffs: GitHub Actions secrets (`gh secret set NAME --repo ...`, which prompts for the value), the gitignored `secrets.enc.env` in the infra repos, and the SOPS files in homeassistant-config and udm-pro (the `sops` command to run locally).

**Non-goal for now:** secrets the agent needs to *use* at runtime (for example, an API key to call a service while testing). If that need comes up, the answer is injection through a proxy, never env vars in the pod.

## Data model (Postgres)
- `threads`: title, `parent_id` for worker threads, repos, status, model, archived
- `messages`
- `turns`: status, usage, failure_reason
- `events`: seq'd SDK messages (jsonb), the source of the transcript and SSE replay
- `approvals`: kind plan|permission|github_action|user_action; pending, approved, rejected or expired; decided_by
- `secret_requests`: one row per secret card, metadata only (repo, branch, path, namespace, Bitwarden names); no column can hold a value
- `sessions`: pod, PVC, state, last_active
- `repos`
- `audit_events`: append-only, never updated or deleted. Fields: actor, thread, kind, target, decision, payload.

Later tables: `automations` and `automation_runs`.

## Phases

### Phase 0: Spike: SDK in a restricted pod (complete)
Results: `docs/plans/agent-hub/spike-findings.md`. All checks ran on the cluster on 2026-12-06; the findings are folded into this plan. git and `gh` through a proxy stub were left to Phase 3, which builds the real github-proxy.
- Run a throwaway agent-host on the devbox image in a PSS-restricted pod using the OAuth token. Verify:
  - streaming input, `interrupt()`, plan mode and ExitPlanMode via `canUseTool`
  - partial messages
  - skills loaded from `~/.claude` and from the repo `.claude/`, including two repos side by side under `/workspace` (whether nested CLAUDE.md files and skills are discovered natively)
  - session resume after the pod restarts on the same PVC
  - git and gh through a minimal proxy stub
  - whether an `ANTHROPIC_BASE_URL` credential proxy works with OAuth
- Acceptance: a written findings note that settles the token-handling approach for item 6 of the capability policy. Any SDK gaps go back into the plan.

### Phase 1: Skeleton and deploy
- New repo: Go controller with `controller` and `migrate` subcommands, Vite/React/Tailwind/shadcn SPA embedded via `embed`, migrations, CI copied from medic (shared `jcwearn/workflows` go-ci, codegen check, image build, labelled release), and a Renovate entry.
- k3s-cluster: `apps/agent-hub/` (use the `/add-app` skill) with:
  - `infrastructure/csi-driver-nfs/storageclass-sandbox.yaml` (`onDelete: delete`, share `/mnt/pool/k8s-nfs-sandbox`; follow how the Loki class was added in #999)
  - truenas-infra (OpenTofu): the `k8s-nfs-sandbox` dataset, its refquota, its NFS export (root/root squash, like `k8s-nfs`) and a short snapshot tier in `snapshots.tf`. This PR has to land before the k3s-cluster PR.
  - namespace, deployment, service, httproute and securitypolicy
  - CNPG postgresql with R2 backup on a free cron slot
  - ExternalSecrets through `/add-secret` (Claude token, GitHub App key, OIDC client secret; R2 backup credentials from `bitwarden-cloudflare`'s `shared.postgres-backup-r2.*`), with the Flux Kustomization depending on `external-secrets-store`; NetworkPolicy, RBAC (controller may create pods, PVCs and Secrets in its own namespace only)
  - CoreDNS rewrite, a mkdocs page, and listings in README, CLAUDE.md and the mkdocs index
- Acceptance: authenticated SPA at `agents.${DOMAIN}`. Threads can be created, listed and renamed, but there is no agent yet.

### Phase 2: Session runtime and chat
Goal: threads run agents. Each thread gets a session pod with its own PVC, sessions reach Anthropic only through the controller's credential proxy, and chat streams to the SPA.

Decisions (2026-12-07):
- **New dependencies:** `k8s.io/client-go`, `github.com/coder/websocket` and `prometheus/client_golang` (Go); `react-markdown` and `remark-gfm` (SPA). agent-host adds only the pinned Agent SDK and uses Node's built-in WebSocket.
- **Minimal session toolchain:** tini, git, gh, node, jq, ripgrep and the Claude binary. go, python, kubectl, flux, kustomize, yq and tofu come in Phase 3/4, when they become useful (kubectl needs Phase 3's read-only RBAC anyway).
- **Bot identity:** the GitHub App is created in Phase 2 for its name and noreply address only (`GIT_BOT_NAME`, `GIT_BOT_EMAIL`; public values). Its private key arrives with Phase 3.
- **Cap 10, evicting the longest-idle session** (see Session pods above).
- **A minimal permission card.** canUseTool must answer something, and without a card a Bash prompt hangs the turn. Phase 2 has a generic allow/deny card (tool name plus input) with a default mode of `acceptEdits`. Phase 4 keeps the plan card, the AskUserQuestion card and the mode picker.
- **Token deltas are not persisted.** `stream_event` deltas are fanned out live without an SSE `id`, and only complete SDK messages are stored. Replay after a reconnect shows finished messages, and live deltas resume from there.
- **Session state stays on the PVC** (Phase 0 check 10). The SDK's `sessionStore` (Postgres) is deferred.
- **A baseline session NetworkPolicy ships now,** not in Phase 3: a pod running arbitrary Bash must not reach the LAN. Phase 3 refines egress for github-proxy.
- **The controller listens on 3 ports:**
  - `:8080`: UI, reachable only from the gateway, as in Phase 1.
  - `:8081`: session traffic (WebSocket and credential proxy), reachable only from session pods. Bearer auth, and none of the UI's auth middleware.
  - `:9090`: metrics, reachable only from Prometheus.
- **The audit table starts now:** `audit_events` (append-only) records session lifecycle: pod create, stop and evict; token issue and revoke; PVC delete.

Steps, in order: 2.0 to 2.6 in agent-hub. K1 can land any time; it stays a draft until the Bitwarden value exists. K2 follows the 2.6 release. agent-hub code PRs are labelled `release:minor`; docs PRs `release:skip`.

#### 2.0 Docs: this breakdown (agent-hub)
- This section, and Phase 2 marked In Progress in `progress.md`.

#### 2.1 Schema and store (agent-hub)
- Migrations:
  - `0002_sessions.sql`: `threads` gains `model` and `status`. New `sessions` table (thread_id, pod, pvc, state starting|running|idle|stopping|stopped|crashed, token_hash, last_active, stopped_reason). New `messages` table (thread_id, client_id, text, state queued|delivered|failed, created_by).
  - `0003_events.sql`: `turns` (thread_id, status, started_by user|agent, usage jsonb, failure_reason) and `events` (thread_id, seq, turn_id, kind, payload jsonb, created_at; unique (thread_id, seq)).
  - `0004_audit.sql`: `audit_events`, append-only, enforced by a trigger that rejects UPDATE and DELETE.
- Store methods:
  - sessions CRUD and state transitions, and lookup by token hash
  - per-thread seq allocation in one transaction, and `EventsAfter(thread, seq)`
  - turns, messages, and `Audit(...)`
- Files: `internal/store/{sessions,events,messages,audit}.go` with tests, and `internal/store/migrations/`.
- Acceptance: embedded-postgres tests cover:
  - seq stays monotonic under concurrent appends
  - replay after a given seq
  - audit UPDATE and DELETE are refused
  - only a hash of each token is stored

  `make test lint` passes.

#### 2.2 agent-host and the session image (agent-hub)
- `agent-host/` (TypeScript; replaces `spike/base/agent-host`): one SDK `query()` in streaming-input mode.
  - At pod start it resumes from `$WORKSPACE/.agent-host/session-id`.
  - It dials the controller's `/session/ws` on `:8081` with `Authorization: Bearer $SESSION_TOKEN`, and reconnects with backoff.
  - Frames up: `hello`, `sdk`, `state` (turn running, background tasks), `delivered` and `error`. Each carries a host seq, and unacked frames are resent after a reconnect.
  - Frames down: `user`, `interrupt`, `stop_task`, `set_model`, `set_mode` and `permission_decision`.
  - canUseTool parks on a `permission_request` frame.
  - `ANTHROPIC_BASE_URL` and `ANTHROPIC_AUTH_TOKEN` come from env, and no token file exists in the pod.
- Protocol: `agent-host/src/protocol.ts` and `internal/relay/protocol.go`, kept in step by shared golden JSON fixtures in `testdata/protocol/` that both test suites decode.
- `agent-host/Dockerfile`:
  - `node:24-trixie-slim`, pinned by digest.
  - apt installs tini, git, ca-certificates, jq and ripgrep. gh is checksum-verified.
  - The SDK and its native Claude binary are installed at build time, so pods no longer download about 400 MB on every start.
  - `ENTRYPOINT ["tini","--","/opt/agent-host/entrypoint.sh"]`, as uid 1000, with a read-only root filesystem.
- `agent-host/entrypoint.sh`:
  - `HOME=/workspace/.home`.
  - gitconfig: `safe.directory '*'`, and `user.name`/`user.email` from `GIT_BOT_NAME`/`GIT_BOT_EMAIL`.
  - Clones agent-config into `~/.claude`, or fast-forwards an existing clone (the spike's `setup.sh` logic), then `exec node`.
- CI: typecheck and vitest for `agent-host/`. `build-image.yml` and `release.yml` gain a second image, `ghcr.io/jcwearn/agent-hub-session`, built from `agent-host/` with the same version tag (a second job using the release job's `version` output).
- Acceptance:
  - vitest against a mocked SDK covers:
    - message → `user` frame → input generator
    - interrupt
    - a permission request parking and resolving
    - resend after reconnect
    - resume-id persistence
  - The image builds for arm64 locally.
  - `docker run` with a read-only rootfs as uid 1000:
    - tini is PID 1
    - the gitconfig carries the bot identity and `safe.directory`
    - agent-config's skills load

#### 2.3 Session manager (agent-hub)
- `internal/sessions` (client-go):
  - Pod:
    - Bare, `restartPolicy: Never`, SA `agent-hub-session` with `automountServiceAccountToken: false`.
    - PSS restricted: uid 1000, read-only rootfs, emptyDir `/tmp`.
    - Topology spread across nodes. Requests 250m/512Mi, limits 2 CPU/4Gi.
    - Labels `agent-hub/thread` and `agent-hub/session`.
  - PVC `thread-<id>` on `truenas-nfs-sandbox`.
  - A per-session Secret holds the bearer token, exposed as `SESSION_TOKEN` and `ANTHROPIC_AUTH_TOKEN`. Each pod start mints a new token and revokes the old hash.
- Lifecycle:
  - `Ensure(thread)` creates the PVC if it is missing, then the Secret and the Pod, and waits for `hello`.
  - `Stop(reason)`.
  - Idle reaper: a session is stopped after 15 minutes with no turn and no background task.
  - Cap: 10 sessions, evicting the longest-idle as above.
  - Crash detection from a pod watch (Failed, OOMKilled or deleted) and a WebSocket-silence timeout. The session becomes `crashed`, and its open turn fails with a reason.
  - Reconcile at startup: adopt labelled pods; rows with no pod become stopped.
  - PVC garbage collection 30 days after `last_active`, audited.
- Config from env: `SESSION_IMAGE`, `SESSION_NAMESPACE`, `SESSION_CAP` (10), `SESSION_IDLE` (15m), `PVC_RETENTION` (720h), `GIT_BOT_NAME`, `GIT_BOT_EMAIL`, `SESSION_LISTEN_ADDR` (`:8081`) and `METRICS_ADDR` (`:9090`).
- `/metrics` on `:9090`: active sessions, starts, evictions, crashes and proxy request counts.
- Files: `internal/sessions/*`, `cmd/agent-hub/main.go`, and `internal/server/server.go` (new listeners).
- Acceptance:
  - Fake-clientset tests cover:
    - the rendered pod spec: security context, no SA token, env and token wiring
    - cap and eviction choice
    - the idle reaper
    - crash → state
    - reconcile
    - PVC garbage collection
    - an audit row for each action
  - A bearer token is accepted only while its session is live.

#### 2.4 Credential proxy (agent-hub)
- `internal/credproxy`, on `:8081` under `/anthropic/`:
  - Authenticates the session's bearer token against its hash.
  - Reads the OAuth token from `CLAUDE_TOKEN_FILE`, and reads it again when the file changes (an ESO force-sync).
  - Swaps in `Authorization: Bearer`, drops `x-api-key`, and adds the `oauth-2025-04-20` beta.
  - Allows only `POST /v1/messages`, `POST /v1/messages/count_tokens` and `HEAD /api/hello`.
  - Streams responses unbuffered.
  - Logs method, path, status and thread only.
- Metrics: `agent_hub_claude_token_age_seconds` (from the file's mtime, or an optional `CLAUDE_TOKEN_ISSUED` date), and request counts per thread.
- Acceptance, against an httptest upstream:
  - The upstream sees the real token; no response to the session carries it.
  - Disallowed paths and methods get 403; a bad or revoked token gets 401.
  - Deltas stream through without buffering.
  - Logs contain no headers or bodies (asserted).

#### 2.5 Relay, persistence, SSE fan-out, chat API (agent-hub)
- `internal/relay`: `GET /session/ws` on `:8081`, with bearer auth.
  - Complete SDK messages become `events` with the next seq.
  - Turns are derived: started by the user, or by the agent when no user message preceded it.
  - `stream_event` deltas are only published live.
  - Payloads over a size cap are truncated with a marker.
- `internal/broker`: in-process pub/sub keyed by thread, with bounded subscriber channels. A slow subscriber is dropped and reconnects with `Last-Event-ID`.
- UI API on `:8080`:
  - `POST /api/threads/{id}/messages`: starts a session if needed. The message stays `queued` until `delivered`.
  - `POST …/interrupt`, `POST …/tasks/{taskId}/stop`, `PATCH …/model`, `POST …/permissions/{reqId}` and `POST …/session/stop`.
  - `GET …/events`: SSE with `Last-Event-ID` replay from Postgres, then live, with a ping every 20 seconds.
- To verify while building: when does the SDK pull a message sent mid-turn? If pulling it from the input generator doesn't match delivery at the tool boundary, mark it delivered on the next SDK message instead.
- Acceptance, with embedded-postgres and an in-process WebSocket fake of agent-host:
  - A message reaches the host as a `user` frame.
  - SDK frames are persisted as events and reach SSE.
  - A reconnect with `Last-Event-ID` replays without gaps or duplicates, and two subscribers see the same order.
  - An agent-started turn is recorded.
  - Interrupt and stop_task reach the host.
  - CrossOriginProtection covers the new POSTs.

#### 2.6 Chat UI (agent-hub)
- Thread view, with an SSE hook (`web/src/lib/events.ts`) that reconnects with `Last-Event-ID`.
- Messages: markdown via react-markdown and remark-gfm, with tokens streaming in live.
- Collapsible tool cards: Bash command and output, Edit/Write diffs, Read path and excerpt, and a generic fallback.
- Composer: undelivered messages show as queued, with "interrupt and send"; an Interrupt button while a turn runs.
- Header: a model picker, and a session badge (starting, running, idle, stopped or crashed) with a Stop control.
- A running-tasks panel with Stop.
- Turns the agent started are marked as such.
- A usage meter from `rate_limit_event` (5-hour and 7-day utilization and reset times). It shows tokens, not dollars.
- The generic permission card.
- Delete `spike/`.
- Acceptance:
  - vitest/RTL tests cover:
    - the event reducer: deltas → message, replay dedup, agent-started turns, queued → delivered
    - tool-card rendering
    - the composer's interrupt and queued states
    - the permission card's POST
  - `npm run build` passes.
  - The layout is usable at 390px wide.

#### K1 Secret, RBAC, NetworkPolicy (k3s-cluster; draft until the Bitwarden value exists)
- `/add-secret agent-hub/agent-hub-claude`: `apps/agent-hub/claude-externalsecret.yaml`, key `CLAUDE_CODE_OAUTH_TOKEN` from Bitwarden `agent-hub.agent-hub-claude.CLAUDE_CODE_OAUTH_TOKEN`. I create the value (a fresh `claude setup-token`); no agent ever sees it.
- `apps/agent-hub/rbac.yaml`, following medic's pattern:
  - SA `agent-hub`, with a Role in its own namespace only:
    - pods: create, get, list, watch, delete
    - persistentvolumeclaims: create, get, list, delete
    - secrets: create, get, delete
  - SA `agent-hub-session`, with no bindings.
- `apps/agent-hub/networkpolicy.yaml`:
  - Controller ingress: `:8081` from session pods, and `:9090` from the prometheus namespace.
  - Controller egress: the API server (the nodes' 6443, as alert-agent does) and HTTPS (443) to the internet, with RFC1918, CGNAT and link-local excluded.
  - A new policy for session pods: no ingress. Egress to DNS, the controller's `:8081`, and HTTPS (443) to the internet with the same exclusions.
- `apps/agent-hub/service.yaml`: a `session` port, 8081.
- Acceptance:
  - `scripts/render.sh apps/agent-hub`, kubeconform and kube-linter pass.
  - After merge the ExternalSecret is `SecretSynced`, and the 0.1.0 controller is unaffected.

#### K2 Deploy Phase 2 (k3s-cluster; after the 2.6 release)
- `deployment.yaml`:
  - The new digest, `serviceAccountName: agent-hub`, and the SA token automounted.
  - Ports 8081 and 9090.
  - The `agent-hub-claude` secret mounted as a file at `/var/run/claude/token` (`CLAUDE_TOKEN_FILE`).
  - Env: `SESSION_IMAGE` (tag@digest), `GIT_BOT_NAME`/`GIT_BOT_EMAIL` from the App, and the cap, idle and retention settings.
  - A higher memory limit for the SSE and WebSocket fan-out.
- `podmonitor.yaml`: the controller's `/metrics`.
- `renovate.json`: a regex customManager for `SESSION_IMAGE`, grouped with the controller image so they bump together.
- Acceptance: Flux reconciles, and the controller logs its session listener and metrics.

#### Phase 2 acceptance (live)
- Two threads run at once, in separate pods on different nodes.
- Stop during `python -c 'while 1: pass'` ends the turn within seconds, and `ps` in the pod shows no `<defunct>` processes.
- After 15 minutes idle the pod is gone. The next message recreates it, and the agent recalls earlier context and lists a file it wrote before.
- An 11th session evicts the longest-idle one, and the eviction is in `audit_events`.
- The session pod has no `CLAUDE_CODE_OAUTH_TOKEN` and no `/var/run/claude`; its `ANTHROPIC_AUTH_TOKEN` is the session token. The controller logs `POST /v1/messages -> 200` with no headers, and a stopped session's token gets 401.
- `git config user.email` in the pod shows the App's noreply address.

### Phase 3: Guardrails and credential isolation
Goal: agents can push and open PRs, but only through a policy-enforcing github-proxy in the controller, which alone holds the GitHub App key. Around it: Claude settings and a PreToolUse hook, a read-only cluster view, rate limits on both proxies, and repo rulesets.

Decisions (2026-12-07):
- **Transport: a forwarder in agent-host.** gh's `http_unix_socket` setting sends plain HTTP over a unix socket with `Host: api.github.com` and github.com paths (checked locally: `GET /user`, `POST /graphql`). So gh needs no GHES host and no TLS. agent-host serves that socket for gh, and `127.0.0.1` TCP for git, as git's HTTP proxy for the owner's repos. It forwards both to the controller's `:8081` with the session token, so no token is written to any git or gh config.
- **New dependency:** `github.com/vektah/gqlparser/v2` (parser only) finds every mutation field in a GraphQL request, through aliases, fragments and multiple operations. The rate limiter is a small hand-written token bucket, so it needs no dependency.
- **Registry for now:** the repos the App is installed on (`GET /installation/repositories`, refreshed periodically). It's installed on exactly the Renovate repos. Syncing from renovate.json and cross-checking come with `@repo` in Phase 4.
- **The "Needs in-UI approval" column:** the policy returns `approve`. Until Phase 4 adds the cards, the proxy refuses those requests with "needs in-UI approval" and audits them as `needs_approval`.
- **ExternalSecret push checks** (the cross-namespace row) stay in Phase 6. In Phase 3, pushes reach only the agent's own `agent/*` branches, which I review in a PR anyway.
- **Rulesets on public repos only.** On GitHub Free the API refuses rulesets and branch protection on private repos, and 11 of the registry's 20 repos are private. On those, the proxy and the App's lack of `administration` are the only guards.
- **`managedSettings` is restrictive-only:** the SDK drops keys that would widen policy. Deny rules go there; `autoMode` and plugins go in the flag-tier `settings` option.
- **The read-only cluster view is in Phase 3:**
  - kubectl in the session image
  - `agent-hub-session` bound to `view`, which on this cluster already includes the Flux, cert-manager and External Secrets read roles, with no Secrets
  - a projected SA token
  - session egress to the API server

  The rest of the toolchain (go, python, flux, kustomize, yq and tofu) comes in Phase 4.
- **Rate limits cover both proxies.** The App's 5000/h quota is shared, so one runaway session could starve the others.

Steps, in order: 3.0 to 3.6 in agent-hub. G1 (GitHub UI, by me) any time before K1 leaves draft; K2 follows the 3.6 release; R1 any time. agent-hub code PRs are labelled `release:minor`; docs PRs `release:skip`.

#### 3.0 Docs: this breakdown (agent-hub)
- This section, the capability-policy notes on rulesets and settings tiers, and Phase 3 marked In Progress in `progress.md`.

#### 3.1 GitHub App client, token minting, registry (agent-hub)
- `internal/github`, adapted from medic's `internal/github/app.go`:
  - `ParsePrivateKey`, the App JWT, and `InstallationToken(repos, perms)`.
  - The installation id is discovered with `GET /app/installations`, not configured.
- `Tokens`: a cache keyed by (repo set, permission set), refreshed 5 minutes before expiry. A token is always narrowed to the request's repo, and to read or write permissions.
- `Registry`: the installation's repos, refreshed every 10 minutes (`GITHUB_REGISTRY_REFRESH`), with `Contains(owner/repo)`.
- Config: `GITHUB_APP_ID`, `GITHUB_APP_KEY_FILE` and (from 3.4) `GITHUB_OWNER`, the key re-read when the file changes, like the Claude token. Unset, the GitHub proxy is off and the controller warns, so a deployment without the key keeps working.
- Metrics: token mints, cache hits, registry size.
- Acceptance, against an httptest GitHub:
  - JWT claims, signed with a test key
  - narrowing: the request body names the repo and permissions
  - cache hits, and refresh near expiry
  - registry refresh
  - no token or key in logs (asserted)

#### G1 GitHub App setup (GitHub UI, by me)
- Repository permissions: Contents, Pull requests, Issues, Workflows and Actions read/write; Checks and Metadata read. Nothing else: no Administration, Secrets or Members. Webhook off.
- Generate a private key and store the PEM in Bitwarden as `agent-hub.agent-hub-github.private-key`. Delete the downloaded file.
- Install on "Only select repositories": the Renovate repos.
- The App ID is public and goes in the deployment as plain env.

#### K1 GitHub key, session view RBAC, session egress (k3s-cluster; draft until the Bitwarden value exists)
- `/add-secret agent-hub/agent-hub-github`: key `private-key` from `agent-hub.agent-hub-github.private-key`.
- `rbac.yaml`:
  - A ClusterRoleBinding of `agent-hub-session` to `view`. `view` already includes the Flux CRDs' read roles, so no extra ClusterRole is needed.
  - No Secrets. Widen on a Forbidden, not in anticipation.
- `networkpolicy.yaml`: session egress adds the nodes' 6443, the same ipBlocks as the controller. The controller's existing 443 egress already reaches GitHub.
- Acceptance:
  - Render, kubeconform and kube-linter pass.
  - After merge the ExternalSecret is `SecretSynced`.
  - 0.7.x is unaffected, since it ignores both changes.

#### 3.2 Policy engine (agent-hub; pure, no I/O)
- `internal/ghproxy`: `Decide(Request) Verdict{Allow|Approve|Deny, Reason, Repo}`. It decides from facts that 3.3 looks up: is the PR or issue the bot's, is the branch this thread's, is the repo in the registry.
- **REST:** a table of method + path patterns. Anything not listed is denied.
  - Allowed:
    - GETs, including Actions logs (the redirect passes through)
    - creating PRs, issues and comments
    - PATCH on the bot's own PR or issue
    - `rerun` and `rerun-failed-jobs`
  - Approve:
    - closing a PR or issue the bot didn't open
    - labels
    - `workflow_dispatch`
  - Denied:
    - merge, and a review with event APPROVE
    - git refs (create, update, delete), releases and tags
    - repo settings, rulesets, collaborators, hooks, keys, secrets and Actions config
    - every DELETE
    - any repo outside the registry
- **GraphQL:** queries are allowed. Mutation fields are checked against an allowlist:
  - allowed: `createPullRequest`, `addComment` and `createIssue`
  - allowed on the bot's own PR only: `updatePullRequest` and `markPullRequestReadyForReview`
  - approve: `closePullRequest` or `closeIssue` on someone else's
  - everything else denied, including `mergePullRequest`, `enablePullRequestAutoMerge`, merge-queue mutations, an APPROVE review and the `delete*` mutations
  - a parse error, or an unknown operation type, is denied
- **git**, from receive-pack's ref commands (old, new, ref):
  - Creating `refs/heads/agent/*` is allowed, and recorded as the thread's.
  - Updating the thread's own `agent/*` branch, force-pushes included, is allowed.
  - Any delete, any `refs/tags/*`, and the default branch are denied.
  - Any other branch needs approval.
  - upload-pack (fetch or clone) is allowed for registry repos.
- Acceptance: a table-driven test covering every row of the capability table, including:
  - `gh pr merge` (GraphQL `mergePullRequest`) and REST `PUT …/merge`
  - auto-merge, and an APPROVE review
  - `git push --delete`, a force-push to main, and a tag push
  - a push to `renovate/*` (approve)
  - a mutation hidden behind an alias, and one in a fragment
  - a repo outside the registry

#### 3.3 github-proxy handler (agent-hub)
- On `:8081`, behind `sessions.Authenticate`:
  - `/github/api/…` (REST)
  - `/github/graphql`
  - `/github/git/{owner}/{repo}.git/{info/refs,git-upload-pack,git-receive-pack}`
- Each request gets a minted token narrowed to its repo, read-only for reads. GraphQL gets a token over the registry. Headers are scrubbed as in credproxy.
- It looks up the facts 3.2 needs:
  - the PR or issue author (by REST, or by GraphQL `node(id)` for mutations)
  - the default branch
  - `agent_refs`
- Migration `0006_agent_refs.sql`: `agent_refs(repo, ref, thread_id, created_at)`. A ref belongs to the thread that created it. An agent branch in repo A grants nothing in repo B, and another thread's branch counts as someone else's.
- receive-pack:
  - The proxy reads the command list and decides.
  - If allowed, it streams the whole request upstream. If refused, it answers with a `report-status` (`ng <ref> <reason>`) on side-band, so `git push` prints the reason.
  - Created `agent/*` refs are recorded only after upstream reports `ok`.
- Every decision becomes an `audit_events` row:
  - kind `github` and actor `thread:<id>`
  - target: `METHOD path`, the mutation, or the ref
  - decision: `allow`, `deny` or `needs_approval`, with the reason
  - payload: repo, the ref's old and new values, and mutation names; never bodies
- Metrics: decisions by kind and verdict.
- Acceptance, against an httptest GitHub:
  - Every refusal in 3.2's table is refused end to end and has its audit row.
  - A refused push leaves upstream untouched. An allowed push reaches upstream and records its ref.
  - Tokens never reach the session, and logs hold no headers.
  - A bad or revoked session token gets 401.

#### 3.4 Session wiring: forwarder, git/gh config, kubectl (agent-hub)
- agent-host `src/ghforward.ts`:
  - `/tmp/gh.sock` maps `api.github.com` paths to `CONTROLLER_URL/github/api` and `/github/graphql`.
  - `127.0.0.1:7071` is git's HTTP proxy for `http://github.com/`, and maps `http://github.com/{owner}/{repo}/…` to `/github/git/…`.
  - Both add `Authorization: Bearer $SESSION_TOKEN` and stream both ways.
- `entrypoint.sh`:
  - The agent-config fetch ignores git's global config, so it stays direct and unauthenticated.
  - Then it writes:
    - `url."http://github.com/$GITHUB_OWNER/".insteadOf` for the owner's https and SSH URLs, and `http.http://github.com/.proxy` set to the forwarder. Remotes still read as github.com, which gh needs to find the repo. Other owners' repos are fetched directly, without credentials.
    - gh's `config.yml` with `http_unix_socket: /tmp/gh.sock`
    - `GH_TOKEN`, as a placeholder the proxy replaces
- Dockerfile: kubectl, pinned and checksum-verified like gh.
- `internal/sessions/spec.go`: with `SESSION_KUBE_VIEW=true`, a projected SA token (1h, rotated by the kubelet); otherwise as today. `GITHUB_PROXY_URL` and `GITHUB_OWNER` are set only when the GitHub App is configured.
- Acceptance:
  - Node tests: the forwarder's path mapping and token injection.
  - A spec test for the token flag.
  - A local container run against a stub controller:
    - `gh pr list`, `gh api graphql`, `git clone` and `git push` all go through the forwarder.
    - Neither the gitconfig nor gh's config holds a token.

#### 3.5 Claude settings and PreToolUse hook (agent-hub)
- `managedSettings.permissions.deny`:
  - `gh pr merge`, `gh repo delete`, and `gh api` with `-X DELETE` or `--method DELETE`
  - `git push` with `--force`, `-f`, `--delete` or `:ref`
  - `kubectl get secret(s)`
  - `helm get values|manifest`
- Auto mode stays enabled (it was disabled until 0.38.0), so plan mode can use the classifier for read-only checks; the deny rules and the hook still run first. Built-in plugins are decided from the live init event at K2, not guessed. No `disableAllHooks` or `allowManagedHooksOnly`: the SDK doesn't say whether its in-process hooks count as managed, so either could turn off this hook.
- `hooks.PreToolUse`, an in-process callback matching Bash:
  - It splits compound commands (`&&`, `||`, `;`, `|`, `$(…)`, `bash -c`) and checks each part against the same rules.
  - A force-push is allowed only to `agent/*`.
  - It refuses with a clear reason.
  - This layer is UX: the proxy is the boundary.
- Protocol: a new up frame `policy_denied{tool, input, rule}`. The relay writes it to `audit_events` (kind `hook`) and to the transcript. The golden fixtures in `testdata/protocol/` are updated for both suites.
- Acceptance:
  - Node tests for each hook rule, including evasions such as `cd x && gh pr merge 1` and `bash -c "git push -f origin main"`.
  - A relay test showing that `policy_denied` writes an audit row.

#### 3.6 Per-session rate limits (agent-hub)
- `internal/ratelimit`: a per-session token bucket and concurrency cap.
- credproxy:
  - `ANTHROPIC_RATE` (default 60/min) and `ANTHROPIC_BURST` (default 20)
  - `ANTHROPIC_CONCURRENCY` (default 4 requests in flight)
- github-proxy: `GITHUB_RATE` (default 300/min) and `GITHUB_BURST` (default 60).
- Over the limit:
  - The response is a 429 with `Retry-After`, and a metric counts it.
  - One `rate_limited` audit row is written each time a session first hits the limit, not one per request.
- Acceptance: tests for burst, refill, the concurrency cap releasing when a stream ends, and per-session isolation.

#### K2 Deploy Phase 3 (k3s-cluster; after the 3.6 release)
- New digests for both images.
- `GITHUB_APP_ID`, `GITHUB_OWNER` and `GITHUB_APP_KEY_FILE`, with the `agent-hub-github` key mounted as a file in the controller only.
- `SESSION_KUBE_VIEW=true`.
- Rate-limit env, if not the defaults.
- Acceptance: Flux reconciles, and the controller logs that the GitHub proxy is on and how many repos the registry holds.

#### R1 Rulesets (the public registry repos; run by me)
- A ruleset JSON and a short `gh api` script in `docs/plans/agent-hub/rulesets/`. The ruleset:
  - targets `~DEFAULT_BRANCH`
  - requires a PR (0 approvals)
  - blocks deletion and non-fast-forward pushes
  - lets the Repository Admin role bypass it
- Renovate automerges through PRs, so it keeps working. Releases push tags only, which the ruleset doesn't cover.
- Repos: agent-hub, alert-agent, ansible-runner, hivemind, jackson-wearn, renovate-config, resume, workflows and world-clock. (dotfiles-coder left Renovate and the App at G1; renovate-config joined the App.)
- jackson-wearn and resume get it without the PR rule (decided 2026-12-07): their workflows (`refresh-resume.yml`, `publish.yaml`) commit straight to main. A GitHub Actions bypass was rejected, because any workflow, including one an agent adds on its own branch, could then push to main.

#### Phase 3 acceptance (live)
- In a session with k3s-cluster cloned, each of these is refused with its reason shown, and has an audit row:
  - `gh pr merge` (by the hook), and the same merge through `gh api graphql -f query='mutation{mergePullRequest…}'` (by the proxy)
  - `git push origin --delete <branch>`
  - `git push -f origin main`
  - `gh api -X DELETE repos/…`
  - `kubectl get secret -A` (by RBAC and the hook)
- `curl` to a LAN address fails. `kubectl get pods -A` works.
- A real PR, end to end:
  - The agent creates an `agent/…` branch, pushes it, and opens the PR.
  - The commit and the PR are the bot's.
  - The audit log shows the allowed push and `createPullRequest`.
- The session pod has no GitHub token in its env, files, git config or gh config. The App key exists only in the controller.
- A tight loop of `/v1/messages` from Bash gets 429s, and the agent's next turn works once the limit refills.

### Phase 4: Claude Code parity
Goal: the Claude Code workflow around the Phase 3 guardrails. Plan approval, AskUserQuestion and a mode picker; approval cards for the "needs approval" actions; handoff cards; `@repo` and multi-repo threads with their skills; the rest of the toolchain; attachments, a file browser and a diff view.

Decisions (2026-12-07):
- **Toolchain:** go, python3 (pip, venv), flux, kustomize, yq and tofu, plus kubeconform and kube-linter, so agents can run k3s-cluster's render checks. Binaries are copied from their official images pinned by digest (`COPY --from=…@sha256`), so Renovate bumps them. python3 comes from Debian, pinned by the base image's digest.
- **Registry:** stays the App installation's repo list. No renovate.json sync or cross-check.
- **Approval-tier actions are asked first** (see Human-in-the-loop, tier 1): a card from the PreToolUse hook, a single-use grant on approval, and the proxy as the backstop. Nothing is held open, and nothing is refused and then retried.
- **Handoff cards don't block:** the MCP tool returns at once, and the answer arrives as a message, fenced as untrusted data.
- **Multi-repo layout as verified in Phase 0:**
  - cwd `/workspace`, with repos at `/workspace/<repo>`
  - skill links `/workspace/.claude/skills/<repo>-<skill>`
  - a generated `/workspace/CLAUDE.md` importing `@<repo>/CLAUDE.md`
  - the query restarted with `resume` when that file changes (deferred until the turn is idle)
  - `reloadSkills()` after linking, so skills appear without waiting for a turn

  The SDK's `register_repo_root` control request has no public `Query` method in 0.3.337, so it isn't used.
- **Scope:** attachments, the file browser and the diff view stay in Phase 4, as its last steps.
- **New dependency:** `zod`, a direct dependency of agent-host for the SDK's `tool()`. It is already in the lockfile as the SDK's peer dependency. A diff library for 4.9, if needed, is asked about at that step.
- Built-in plugins stay on.

Steps, in order: 4.0 to 4.9 in agent-hub, one PR each. K1 follows the 4.4 release, K2 the 4.7 release, and K3 the 4.9 release. agent-hub code PRs are labelled `release:minor`; docs PRs `release:skip`.

#### 4.0 Docs: this breakdown (agent-hub)
- This section, the registry and Human-in-the-loop wording, and Phase 4 marked In Progress in `progress.md`.

#### 4.1 Decisions that carry answers, and the permission mode (agent-hub)
- Protocol:
  - `permission_decision` gains `updatedInput` (AskUserQuestion answers), `mode` (a mode to switch to after an allow) and `remember` (apply the SDK's `suggestions`).
  - `permission_request` gains `suggestions`.
  - `state` gains `mode`.
  - Mirrored in `protocol.ts` and `protocol.go`, with the fixtures in `testdata/protocol/` updated.
- `host.ts`:
  - canUseTool returns `updatedInput` and, when remembered, `updatedPermissions`. After an allow with `mode` it calls `setPermissionMode` (plan → default or acceptEdits).
  - A deny carries its message ("Keep planning" and the feedback).
  - The mode is reported from each init and after every change.
- Migration `0007_thread_mode.sql`: `threads.mode`, default `acceptEdits`. `PATCH /api/threads/{id}/mode` stores it and sends `set_mode`. The session spec sets `START_MODE` from it.
- `POST …/permissions/{reqId}` accepts `answers`, `mode` and `remember`, and the `permission_decision` event records them.
- Files: `agent-host/src/{host,protocol}.ts`, `internal/relay/{protocol,relay}.go`, `internal/server/chat.go`, `internal/store/threads.go`, `internal/sessions/spec.go`.
- Acceptance:
  - Host tests:
    - answers reach `updatedInput`, keyed by question text
    - an allow with `mode` calls `setPermissionMode`
    - a deny carries its message
    - remembered suggestions become `updatedPermissions`
  - Both suites decode the fixtures.
  - Chat tests: the mode PATCH persists and reaches the host, and a decision with answers is recorded.
  - A spec test for `START_MODE`.

#### 4.2 Plan card, question card, mode picker (agent-hub, SPA)
- `PlanCard`: ExitPlanMode's plan as markdown, with **Approve** (→ default), **Approve and auto-accept edits** (→ acceptEdits) and **Keep planning** (a deny with a feedback box). A reply typed in the composer while the card is open is sent as Keep planning with that text.
- `QuestionCard`: AskUserQuestion's options (with their previews), multi-select, an "Other" box, and "Reply in chat instead" (a deny with a note).
- `PermissionCard`: "Allow and don't ask again" when the request has suggestions.
- `SessionBar`: a mode picker (Default, Accept edits, Plan) showing the reported mode.
- `transcript.ts`: the mode, and permission items by tool (plan, question, generic).
- Acceptance:
  - RTL tests: each card's POST body (answers keyed by question text, the mode on approve, the feedback), the mode picker's PATCH, and the reducer's mode.
  - `make web` passes, and the layout is usable at 390px.

#### 4.3 Approval cards for GitHub actions (agent-hub)
- `policy.ts` `classifyApproval(command)`, pure, using the same splitter as `checkCommand`. It recognises:
  - `git push` to a branch that isn't `agent/*`
  - label changes (`gh pr|issue edit --add-label/--remove-label`, `gh label`, `gh api …/labels`)
  - closing a PR or issue (`gh pr|issue close`, `gh api` with `state=closed`)
  - `gh workflow run` and `gh api …/dispatches`

  It returns action descriptors `{action, repo, target}`.
- `host.ts`, in the PreToolUse hook:
  - It fills in the repo from `-R` or the cwd's `origin`, and the push target from the refspec or the upstream, with read-only git calls.
  - It returns `permissionDecision: 'ask'`, so the card appears in every mode, and adds `approvals[]` to the `permission_request` frame.
  - A command it can't resolve still asks, with the descriptor marked unresolved.
- Controller:
  - Migration `0008_approvals.sql`: `approvals(id, thread_id, kind github_action|user_action, status pending|approved|rejected|expired|used, request jsonb, decided_by, decided_at, expires_at)`.
  - On an allow, `Decide` writes a `github_action` grant per descriptor, single use, expiring after 10 minutes.
  - github-proxy: an `Approve` verdict looks for a matching unused grant for the thread (repo and ref; repo, number and action; or repo and workflow). If one matches, the proxy consumes it and forwards the request, audited `allow` with `approved_by`. Otherwise it refuses as before, with a message that explains the card.
- SPA: the permission card says what will happen, e.g. "This will push to `renovate/x` in k3s-cluster".
- Files: `agent-host/src/{policy,host,protocol}.ts`, `internal/ghproxy/*`, `internal/store/approvals.go`, `internal/relay`, `web/src/components/chat/PermissionCard.tsx`.
- Acceptance:
  - Policy tests: each approval row of the capability table is recognised, in compound commands too, and allowed or denied commands are not.
  - Proxy tests:
    - a grant lets exactly one matching request through
    - another ref, repo or PR is refused
    - an expired or used grant is refused
    - with no grant, the request is refused and audited `needs_approval`
  - A store test: a grant is used once, even under concurrent requests.

#### 4.4 Handoff cards (agent-hub)
- agent-host `src/mcp.ts`: an in-process MCP server `agent-hub` (`createSdkMcpServer`, `tool()` with zod) with `request_user_action(title, why, branch?, commands[], expected_outcome)`. It sends a sequenced `user_action` frame and returns "card #N raised; the answer will arrive as a message".
- Controller:
  - The relay stores a `user_action` approval and its event.
  - `POST /api/threads/{id}/handoffs/{approvalId}` takes `{response: done|output|declined, text}`. It records the decision and queues a message to the agent (`createdBy: handoff`, any output fenced as untrusted) through the normal message path.
  - Audit kind `handoff`.
- SPA `HandoffCard`:
  - copyable commands, with `git fetch && git switch <branch>` prepended when a branch is given
  - **Done**, **Done, here's the output** (a paste box) and **Declined** (with a reason)
- Acceptance:
  - A host test: the tool sends the frame and returns at once.
  - Relay and chat tests: the approval row, the event, the audit row, the message queued and delivered, and the fencing.
  - RTL for the card.

#### 4.5 Session toolchain (agent-hub)
- `agent-host/Dockerfile`:
  - `COPY --from=` digest-pinned images: golang (`/usr/local/go`), flux-cli, kustomize, yq, opentofu, kubeconform and kube-linter.
  - apt adds python3, python3-pip and python3-venv.
  - `PATH` covers the new tools, and `GOTOOLCHAIN=local`. Go's caches live under `$HOME`, on the PVC.
- `renovate.json`: the new images are picked up, and grouped if they're noisy.
- Acceptance:
  - Each image has arm64 and amd64 builds.
  - The arm64 image builds locally. In a read-only-rootfs run as uid 1000:
    - every tool prints its version
    - `go build` of a hello module works
    - `pip install --user` works
  - The image size is recorded in `progress.md`.

#### 4.6 `@repo` and the multi-repo workspace (agent-hub)
- `GET /api/repos`: the registry (name, default branch, private).
- Migration `0009_thread_repos.sql`: `thread_repos(thread_id, repo, added_at, added_by)`.
- Messages:
  - `POST …/messages` accepts `repos[]`, checked against the registry.
  - New repos are recorded and sent as a `checkout{repos}` frame before the `user` frame. On hello, the thread's repos are sent again.
- agent-host `src/workspace.ts`:
  - It clones `/workspace/<repo>` through the forwarder, or fetches if the clone exists.
  - It links each `.claude/skills/*` as `/workspace/.claude/skills/<repo>-<skill>`, then calls `reloadSkills()`.
  - It regenerates `/workspace/CLAUDE.md`. If the file changed, it restarts the query with `resume` once the turn is idle, keeping the input queue.
  - It sends a sequenced `workspace{repos, repoSkills}` frame, stored as an event.
- MCP tool `checkout_repo(name)`: asks the controller (`POST /session/repos` on `:8081`), which checks the registry and records the repo, then checks it out the same way.
- Acceptance:
  - Host tests with a temp dir and a fake git:
    - the clone
    - the link names
    - the CLAUDE.md content
    - a restart only when the file changed and only when idle
    - the queue surviving the restart
  - Relay and chat tests: the checkout frame comes before the user frame, a repo outside the registry gets 400, and hello sends the repos again.

#### 4.7 `@repo` and `/skill` autocomplete, repo chips (agent-hub)
- Composer:
  - `@` autocompletes from `/api/repos`, several per message.
  - `/` autocompletes from the init event's `slash_commands` and the repo skills' directory names from the `workspace` event.
- `GET /api/threads/{id}/repos`: each repo with the thread's branches from `agent_refs` and their PRs (number, state, draft, URL), looked up through the App and cached for about 30 seconds.
- Header: repo chips with the branch and PR status, linking to GitHub.
- Acceptance: RTL tests for both autocompletes (keyboard and touch) and the chips, and API tests for the repos endpoint against a fake GitHub.

#### 4.8 Attachments (agent-hub)
- Migration `0010_attachments.sql`: `attachments(id, thread_id, message_id, name, media_type, size, data bytea)`. Caps: 10 MB a file and 5 files a message.
- `POST /api/threads/{id}/attachments` (multipart, behind CrossOriginProtection). Messages reference attachment ids.
- The `user` frame carries attachment refs, and the host fetches them from `GET /session/attachments/{id}` on `:8081`, its own thread's only.
  - Images (png, jpeg, gif, webp) become image content blocks.
  - Other files are written to `/workspace/.attachments/<message>/<name>`, and the text names them.
- SPA: an attach button, paste and drop, and thumbnails in the message.
- Acceptance: the size and type caps, another thread's attachment id gets 404, the host builds the content blocks, and RTL for the composer.

#### 4.9 Workspace file browser and diff view (agent-hub)
- Request and response frames, with ids and a timeout: `fs_list`, `fs_read` (capped), and `git_status` and `git_diff` per repo. The host answers only for paths under `/workspace`, after resolving `..` and symlinks.
- API: `GET /api/threads/{id}/files?path=`, `…/files/content?path=` and `…/repos/{repo}/diff`. Without a live session they answer 409, "start the session".
- SPA: a files panel (a tree and a file viewer) and a diff view per repo. A diff library, if one is needed, is asked about first.
- Acceptance: host tests for escapes (`..`, absolute paths, symlinks out of the workspace), relay tests for request, response and timeout, and RTL for the panel.

#### K1 Deploy the cards (k3s-cluster; after the 4.4 release)
- Both image digests in `apps/agent-hub/deployment.yaml`. No new secrets or RBAC.
- Live checks:
  - plan → approve → execute
  - an AskUserQuestion answered
  - a push to a non-agent branch: allowed after a card, refused without one
  - a handoff answered

#### K2 Deploy the toolchain and multi-repo (k3s-cluster; after the 4.7 release)
- Both image digests. The session's 443 egress already reaches the Go, PyPI and OpenTofu registries.
- Check the session pod's start time and the image pull with the larger image.

#### K3 Deploy attachments and the file browser (k3s-cluster; after the 4.9 release)
- Both image digests, then the Phase 4 live acceptance.

#### Phase 4 acceptance (live)
- Plan → approve → execute → PR works from the phone.
- One thread with `@k3s-cluster @alert-agent` opens one linked PR per repo, uses a repo skill from each, and shows both in its repo chips.
- A push to a `renovate/*` branch: the card names it; approving lets it through, audited with who approved; denying stops it.
- A handoff card answered with output, which the agent then uses.
- An attached image is read by the agent, and the diff view shows the agent's uncommitted change.

### Phase 5: UI/UX, a calmer, Claude-web-like chat
Goal: the chat should feel like claude.ai's web app: a centred reading column, a rounded composer with the model and mode under it, quiet chrome, and one thing at a time. Today the top bar spends space on settings that rarely change, questions arrive as one block, nothing shows the agent is working, and the message box doesn't grow.

Decisions (2026-12-08, with the owner):
- **Order:** this comes before secret handoff, which moved to Phase 6. The secret breakdown already drafted in an agent-hub thread is renumbered to 6.x when it resumes.
- **Mobile:** the mobile layout pass, screenshots and PWA manifest move here from the old audit phase.
- **Screenshots first:** a no-backend preview of each UI state, captured at phone and desktop widths, so every later step can be checked by eye and by an agent. Playwright is a new dev dependency and is asked about at 5.1.
- **Builder:** built from a local session that can check each step in a browser.

Steps (agent-hub; code PRs `release:minor`, docs PRs `release:skip`):

#### 5.0 Docs
- This section, the renumbering of later phases, and progress.md.

#### 5.1 UI preview and screenshots
- A `web/src/preview/` route, built in dev and the preview build only and never served by the controller. It renders named states from fixture transcripts with no backend:
  - an empty thread
  - streaming
  - working with a tool running
  - questions, a plan card, a permission card, a handoff card
  - the files panel
  - a long composer
- Fixtures are built with `reduce`/`emptyTranscript` from `web/src/lib/transcript.ts`, as its tests do.
- `make screenshots` (`scripts/ui-screenshots.sh`) captures each state at 390×844 and 1280×800 into an ignored `web/screenshots/`.
- Acceptance: every state at both sizes. From here on, each UI PR lists the states it changed.

#### 5.2 Shell and composer
- **Header:** one slim row with the drawer button (on a phone), the title (rename stays), a status dot with the state as a tooltip, the Files icon, and a "⋯" menu with Stop session and plan usage. Repo chips sit in the row on desktop and wrap under it on a phone.
- **Composer card:**
  - Rounded and centred, at the transcript's width.
  - The textarea grows with its content up to about 40% of the viewport, then scrolls.
  - "+" opens attach. The send arrow sits inside the card and becomes a square Stop while a turn runs. Queue and Interrupt-and-send move to a small menu.
  - Model and mode sit under the card as quiet text buttons.
- **Transcript:** a centred `max-w-3xl` column. Assistant text without a bubble; user messages in a subtle bubble.
- **New thread:** a centred greeting with the composer under it, until the first message.
- The header-hiding added for phones goes if the slimmer header makes it unnecessary.
- Acceptance: RTL tests that the moved pickers still PATCH, Stop interrupts, the box grows and "+" attaches; screenshots.

#### 5.3 Working indicator and tool steps
- While a turn runs, the transcript ends with "Working", the current activity ("Running Bash", "Waiting for you" while a card is open) and the elapsed time, derived in `transcript.ts`.
- Consecutive tool calls between two texts fold into one "Ran N steps" row that expands. A failed step keeps its group open and marked.
- Acceptance: reducer tests for the activity, RTL for folding and failure, and screenshots.

#### 5.4 Cards, one thing at a time
- **QuestionCard as a stepper:**
  - "Question 1 of 3", one question at a time.
  - A single-select pick advances; multi-select and Other use Next. Back is available.
  - It ends with a summary and Submit. The POST body is unchanged.
  - "Reply in chat instead" stays.
- **Compact cards:** plan, permission and handoff cards show a short head and the first lines, with "Show all". Their actions stay visible. Decided cards shrink to one line.
- Acceptance: RTL for stepping, back, multi-select, an unchanged submit body, and compact or expanded cards; screenshots.

#### 5.5 Automatic thread titles
- A thread still titled "New thread" gets a title from its first user message:
  - without `@repo` or `/command` tokens and markdown
  - the first sentence, at most 60 characters on a word boundary
- A manual rename always wins.
- Acceptance: table tests for the title function, a store test that a rename isn't overwritten, and a chat test that only the first message titles the thread.

#### 5.6 Mobile pass and polish
- Every preview state reviewed at 390px: tap targets of at least 40px, the composer with the keyboard up, the files panel, long code and tables.
- The PWA manifest and icons.
- Acceptance: the screenshot set reviewed with the owner, and a phone check.

#### K1 Deploy (k3s-cluster; after the 5.6 release)
- Both image digests, and nothing else expected. Interim deploys on request.

Acceptance (live, in Chrome and on the phone):
- The header is one slim row, and model and mode change from under the composer.
- A long message grows the box. Send becomes Stop while the agent works, and Stop interrupts.
- A running turn always shows "Working" with its activity, and tool runs are folded.
- A 3-question AskUserQuestion is answered one question at a time, and the agent receives all three answers.
- A new thread is titled from its first message.

#### Polish pass (5.7–5.10, added 2026-12-08)
After 0.31.0 was deployed (k3s-cluster #1326) the owner found the UI "a lot better" but still short of polished. The pass uses Anthropic's `frontend-design` plugin for the critique, shadcn/ui primitives where hand-built widgets fall short, and an accessibility audit.

##### 5.7 Critique and punch list (this section)
Brief: a control room where one developer steers coding agents from a laptop or phone. Its main job is reading long agent output and answering the agent quickly. It should feel calm like claude.ai without copying it, and in particular without claude.ai's terracotta accent.

Design plan:
- **Colour:** neutral graphite, warmer and lighter than today's near-black zinc (`oklch(0.141 …)`, close to #09090b), with raised surfaces one step lighter. Light mode stays near-white with no cream. **One signal hue, amber, and it means "needs you"**: open cards, "Waiting for you", the attention dot. Activity (working, streaming) is a neutral pulse. Green is dropped, and idle shows no dot. Diff red and green stay, because they carry meaning there.
- **Type:** IBM Plex Sans for the interface and prose, IBM Plex Mono for commands, paths and diffs. One engineering family, chosen for the subject. Self-hosted, so the CSP stays `'self'`. Scale: 13 / 15 / 17 / 28. Prose at 15px with 1.6 line height (16px on a phone).
- **Layout:** transcript text at most about 68 characters wide (about 42rem). Cards, tool rows and tables may use the full 48rem column. Turns get rhythm: a bigger gap before each user message than between the agent's own parts.
- **Principle:** the agent's words come first. Everything around them (steps, status, chrome) is quieter, and amber is spent only where the user has to act.

Punch list, ranked (step, then finding, then fix):
1. **5.8 Reading width.** At 14px in a 48rem column a line runs about 100 characters, too long to read comfortably. Use 15px prose capped near 68 characters.
2. **5.8 Body size and rhythm.** Every item has the same `gap-3`, so turns run together. Put more space above each user message and tighten the space inside a turn.
3. **5.8 Typeface.** It is the system default. Use IBM Plex Sans and IBM Plex Mono (**new dependency**, below).
4. **5.8 Signal colours.** A green status dot, an orange working pulse, amber card borders and a blue diff hunk each mean something different. Apply the one-signal rule above. Replace the "Idle" green dot with no dot.
5. **5.8 Button hierarchy.** On dark, filled light buttons (Allow, Approve, Done) dominate their cards, and a disabled primary (Next) reads as a heavy grey slab. Give each card one primary, make the rest ghost or outline, and make the disabled state low-contrast.
6. **5.8 Ground.** The near-black zinc is the generic "black with one bright accent" look. Raise it to graphite and lift the surfaces (cards, composer, user bubble) one step.
7. **5.9 Menu and tooltip.** The ⋯ menu is hand-built (no arrow-key navigation, no focus return) and the status dot relies on `title`. Use shadcn `DropdownMenu` and `Tooltip`.
8. **5.9 Form controls.** The question cards' radios and checkboxes are unthemed, white circles on dark. Theme them with CSS `accent-color` and focus rings. No new dependency.
9. **5.10 Folded steps.** The row carries a chevron, label, tool icon and a monospace command. Show only the label and the last step's summary, dimmed; the icon appears only once opened.
10. **5.10 Header rename.** The pencil is always visible. Make the title itself the rename control (tap or click), and add "Rename" to the ⋯ menu.
11. **5.10 Sidebar.** Each thread takes two lines, one of them a relative time. Use one-line titles grouped under Today, Yesterday and Earlier, with the time on hover. A plainer footer.
12. **5.10 Tables in prose.** They have full grid borders. Use horizontal rules only, a header weight, and number columns that line up.
13. **5.10 Composer.** The disabled send button is a solid grey disc. Make it an outline until there is something to send.
14. **5.10 Accessibility audit** (see below). Fix contrast, labels and focus, and respect reduced motion.

Decisions for the owner:
- **New dependencies:**
  - `@fontsource-variable/ibm-plex-sans` and `@fontsource/ibm-plex-mono`, for the font files.
  - `@radix-ui/react-dropdown-menu` and `@radix-ui/react-tooltip`, for the shadcn components. Added as individual packages, as `@radix-ui/react-dialog` already is, not through shadcn's umbrella `radix-ui` package.
  - Native `<select>` stays for model and mode, because it keeps the phone's own picker. No `ScrollArea`.
- **Audit tool:** the `web-perf` skill needs the `chrome-devtools` MCP server, which this setup doesn't have. Either the owner adds it (`npx chrome-devtools-mcp@latest`), or the audit runs as a one-off `npx lighthouse` against the live UI in the owner's Chrome. Either one is a download the owner approves.

##### 5.8 Tokens and type: items 1–6.
##### 5.9 shadcn menu and tooltip; themed controls: items 7–8.
##### 5.10 The rest of the punch list and the audit fixes: items 9–14, then a redeploy.

### Phase 6: Secret handoff
`request_secret` and the secret card. Values never pass through agent-hub (see Human-in-the-loop, tier 3). This replaces the earlier in-UI `sops --encrypt` design, which k3s-cluster's move to Bitwarden made obsolete.

Planned in thread 20 (2026-12-08) as Phase 5, and renumbered to 6 when UI/UX became Phase 5. Owner decisions:
- **The cross-namespace gate is on the card.** Risky keys (`shared.*`, another namespace's prefix, or the `bitwarden-cloudflare` store) make the card an approval first. The github-proxy is unchanged, and PR review stays the real gate.
- **The merge signal is polled** through `BranchPR`, and the agent checks `SecretSynced` with its read-only kubectl (the session ServiceAccount can already list ExternalSecrets).
- **New direct dependency:** `sigs.k8s.io/yaml`, already in go.mod as indirect.
- Secret cards get their own table, as handoffs did in 4.4.

**Threat model.** The agent writes the ExternalSecret and calls `request_secret`, so every field the check reads (path, namespace, store, keys, the kustomization beside it) is chosen by a possibly adversarial agent. The check must hold for any value of them; a rule that only covers some paths fails closed (approval) outside them. Secrets live under `infrastructure/` as well as `apps/<namespace>/`.

Steps: 6.0, 6.1a, 6.1b and 6.2–6.4 in agent-hub, one PR each, then K1 in k3s-cluster after the 6.4 release.

#### 6.0 Docs (this section)
The breakdown, the reworded capability row and tier 3, the data-model line, and progress.md.

#### 6.1 The ExternalSecret check (controller: pure, plus GitHub reads)
Planned in detail on 2026-12-09, with the adversarial pass and a fresh review subagent. It is split into two PRs.

Survey of k3s-cluster's 40 ExternalSecret files, which the rules are checked against:
- All use `external-secrets.io/v1` with `ClusterSecretStore` `bitwarden` or `bitwarden-cloudflare`. `infrastructure/k3s-server/etcd-s3-externalsecret.yaml` mixes the two with `data[].sourceRef.storeRef`.
- All set `metadata.namespace`. Under `apps/<x>/` it equals `<x>`; under `infrastructure/` it often doesn't (`k3s-server` → `kube-system`).
- Two files hold two ExternalSecrets each (`flux-operator`, `alert-agent`).
- All keys are `<ns|shared>.<secret>.<key>` in ASCII. None of the files has a tab, CR, non-ASCII byte, `&`, `*`, `!` or `<<`.
- Kustomizations on those paths use only `apiVersion, kind, resources, namespace, configMapGenerator`, with local resources. A kustomization's `namespace:` overrides `metadata.namespace`.
- `./apps` has no kustomization.yaml (Flux generates one), and Flux substitutes `${VAR}` from cluster-vars.

##### 6.1a GitHub reads (agent-hub)
- `github.Client.File(repo, ref, path)` uses the contents API with a read token.
  - A 404 returns `ErrNoFile`.
  - Only a regular file is returned: it must have `type: file`, the same path (a symlink resolves to its target, so it is refused), base64 encoding and at most 1 MiB.
  - Callers pass a commit SHA, so every read sees one tree.
- `github.Client.ChangedFiles(repo, base, head)` uses the compare API and returns the merge base and the changed files (with a rename's old path). 300 files, where GitHub may cut the list short, is an error.
- Acceptance: client tests against the fake GitHub.

##### 6.1b The check (agent-hub; new `internal/secrets`, pure)
- `Fetch` reads at fixed commits:
  - the changed files since the default branch;
  - the ExternalSecret;
  - every kustomization candidate from its directory up to the root;
  - the changed files in `apps/<ns>/` (up to 20);
  - the same file at the merge base.

  A 404 means absent; any other error fails closed.
- `Check` refuses, in a message for the agent, when:
  - The path isn't clean, relative, `[A-Za-z0-9._/-]`, `.yaml`/`.yml`, at most 8 segments.
  - The bytes aren't printable ASCII plus newline, contain `&`, `*`, `!` or `<<`, or exceed 64 KiB.
  - Documents split only on exact `---` lines. Other `---` lines, `...` and `%` directives are refused.
  - Parsing with `yaml.YAMLToJSONStrict` fails (duplicate keys), or a typed decode fails.
  - A document is anything but `external-secrets.io/v1` `ExternalSecret`. Several ExternalSecrets in a file are fine if they share a namespace.
  - `secretStoreRef.kind` isn't explicitly `ClusterSecretStore`, or the name isn't `bitwarden`/`bitwarden-cloudflare`. The same rule applies to `data[].sourceRef.storeRef`. `generatorRef` and `dataFrom` are refused.
  - A key isn't `^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+){2}$`, or `metadata.name`/`target.name` isn't a DNS name (so no `${VAR}`).
  - Namespace:
    - The kustomizations on the path that set `namespace:` disagree with each other or with `metadata.namespace`.
    - There is no namespace at all.
    - Two kustomization filenames sit in one directory.
  - The requested keys don't equal the keys the branch adds: the head's (namespace, store, key) triples minus those in the file at the merge base. Adding no new key is also refused.
- Each added key is `own` or `approval`. Every reason that applies is listed:
  - **Store:** the key is read from `bitwarden-cloudflare`.
  - **Key name:** the `shared.` prefix (whatever the namespace); a first segment that isn't the namespace.
  - **Location:** the path isn't `apps/<ns>/<file>` in namespace `<ns>`, so everything in `infrastructure/` needs approval.
  - **Other changes on the branch:**
    - a changed file, or a rename's old path, outside `apps/<ns>/`;
    - a changed kustomization other than the directory's own, or a changed file mentioning `fluxcd.io`, inside it;
    - more than 20 changed files.
  - **Kustomization on the path:** a field outside the allowlist, or a non-local resource.
  - **ExternalSecret fields outside the allowlist:**
    - `metadata.{name, namespace, labels, annotations}`
    - `spec.refreshInterval`
    - `secretStoreRef`
    - `target.{name, creationPolicy: Owner, template.{type: Opaque, metadata}}`
    - `data[].{secretKey, remoteRef.key, sourceRef.storeRef}`
- `sigs.k8s.io/yaml` becomes a direct dependency.
- Acceptance: table tests (one row per refusal and per approval reason, multi-document files, keys added to an existing file, the namespace from kustomization), a `Fetch` test with a fake getter, and a local sanity run over the 40 k3s-cluster files.

##### Adversarial findings (both passes) and how they are handled
- **A kustomization elsewhere** includes the file (`resources: [../x]`) and sets `namespace:`; or **a Flux Kustomization in `clusters/`** sets `targetNamespace` or patches. Either way a key that looks own lands in another namespace.
  - Handling: any change outside `apps/<ns>/` makes every key approval, and so does a changed Flux file inside it.
- **Kustomizations on the path:** patches, components or replacements could rewrite the ExternalSecret; `resources: [../victim]` with `namespace:` could move another app's secret.
  - Handling: the field allowlist, local resources only.
- **Namespace precedence:** a kustomization's `namespace:` beats `metadata.namespace`.
  - Handling: they must agree, else refuse.
- **Store:** an omitted `secretStoreRef.kind` defaults to a namespaced `SecretStore`, which the PR could define with the name `bitwarden`; `sourceRef` overrides the store per item.
  - Handling: `kind` must be explicit; the same rule applies per item.
- **Hidden documents and parser differences:** a `ClusterExternalSecret` fanning out to namespaces, or a hidden extra document; yaml.v2 and kyaml disagree on anchors, merge keys, tags, duplicate keys and Unicode line breaks.
  - Handling: strict kinds, the byte rules and our own document split.
- **Dangerous ExternalSecret fields** a typed decode would silently drop: `creationPolicy: Merge`, service-account-token secret types, `templateFrom`, `remoteRef.property`.
  - Handling: the field allowlist makes the key approval.
- **Keys:** `${VAR}` substituted by Flux, or homoglyphs shown on the card.
  - Handling: ASCII and DNS-name rules.
- **A namespace named `shared`.**
  - Handling: the `shared.` rule applies regardless of namespace.
- **A requested subset** that hides a risky key.
  - Handling: requested keys must equal the added keys, and every added key is classified.
- **A fixed system-namespace list** fails open.
  - Handling: replaced by "own only under `apps/<ns>/`".
- **The branch changes after the check.**
  - Handling: reads are pinned to one commit, and 6.2 and 6.4 re-check.
- **Residual: reusing an existing key in the same namespace.**
  - Low impact, since that namespace can already mount the existing Secret. Left to PR review.
- **Residual: RBAC or workloads elsewhere in the PR, and an ExternalSecret pushed without `request_secret`.**
  - Left to PR review, which remains the real gate.

#### 6.2 `request_secret` end to end (agent-host, controller)
Planned in detail on 2026-12-10, with the adversarial pass, a fresh review subagent, and a second review of the reuse check the owner asked for on #67.
- **The tool:** agent-host `mcp.ts` `request_secret(repo, branch, externalsecret_path, keys[{bitwarden_name, description, kind: entered|random}])`, with zod limits.
  - It is synchronous like `checkout_repo`: it POSTs `/session/secrets` on `:8081` and returns either the refusal or "Secret card <id> is in front of the user [as an approval first for: …]; keep the PR a draft until Created".
  - A non-JSON reply (no GitHub App, so no route) becomes a pointer to `request_user_action`.
  - It is in `allowedTools`. Its description sends other secret kinds (GitHub Actions secrets, `secrets.enc.env`, SOPS) and changed values (force-sync) to `request_user_action`.
- **`secrets.Checker`** (`internal/secrets/run.go`):
  - `request_secret` works only in `SECRETS_REPO` (default `jcwearn/k3s-cluster`).
  - The branch must be one the calling thread created (`AgentRefOwner`): not `refs/…`, not the default branch, and pushed.
  - It resolves the branch head and the default branch's **tip** to SHAs and runs 6.1's `Fetch` and `Check` against them.
- **Keys already in use** (asked for by the owner on #67):
  - For `apps/<ns>/<file>`, `Fetch` lists the tree at main's tip with the new `github.Client.Tree` (a truncated tree is an error). It reads every regular file under `apps/<ns>/`, at any depth and with any extension except images and fonts, including the requested path: at most 100 files of at most 256 KiB.
  - An added key found there as a whole token, case-insensitively, needs approval ("already used in "<file>" on main").
  - So does any key when files were left unread (links, submodules, too large, over the cap), or when an `external-secrets.io` file there fails the parse, since it could read keys without naming them (`dataFrom`, UUID keys).
- **6.1b changes:** `Result.Digest` (the file's sha256); changed paths in reasons quoted with `QuoteToASCII`; at most 10 reasons a key, then "and N more".
- **Migration `0015_secret_requests.sql`** (#69 took 0014): one row per card.
  - Columns: repo, branch, path, namespace, names, commit, merge base, main commit, digest, `checked_commit`, keys (name, store, class, reasons, description, kind), status (`needs_approval|pending|created|declined|synced_notified`), decline `reason`, `pr_number`, message and decider columns.
  - Metadata only: the only free text is the agent's one-line description of each key (≤300 printable characters), and the audit leaves it out.
  - One open card per file (a partial unique index); at most 3 open cards per thread.
- **`POST /session/secrets`:**
  - Decoded with `DisallowUnknownFields`, so a `value` field anywhere gets 400.
  - A refusal answers 422, a GitHub failure 502, a second card for the file 409, and a fourth open card 429.
  - Otherwise it records the card (needs_approval if any key needs it, else pending), publishes `secret_request`, and answers 200 with the id and each key's class.
  - Every outcome is audited as kind `secret`, refusals included.
- **`POST /api/threads/{id}/secrets/{requestId}`:**
  - Takes `{response: approve|created|declined, reason?}`, decoded with `DisallowUnknownFields`, so a `value` field gets 400.
  - Declined needs a reason from a fixed list (`wrong_keys | not_now | use_handoff | other`). There is no free text, so nothing I type can carry a value.
  - States: `approve` only from `needs_approval`; `created` only from `pending`; `declined` from either.
  - **Approve and Created re-check the branch first.** A refusal, or any difference in the digest, namespace, names or a key's store, class or reasons, answers 409 "the ExternalSecret changed; decline it and ask again". GitHub down gives 502; no GitHub App gives 503, though Decline still works. The re-check's commit is stored as `checked_commit`.
  - The state change is a conditional UPDATE. Approve answers 200 with the card. Created and Declined queue a message (fixed sentences, nothing to fence) and answer 202 through `deliver`. Each decision is audited.
- Acceptance:
  - `Tree`, `Checker`, `Fetch` and reuse tests;
  - store tests for states, limits and "no value column";
  - session-endpoint and chat tests for each code and the re-check;
  - **tests that a body with a value field gets 400 on both endpoints**;
  - agent-host tests for the tool, its schema and `controllerSecrets`.

#### 6.3 SecretCard (SPA)
- Approval stage: each risky key with its reason; Approve and Decline.
- Secret stage: the repo, branch and path; each Bitwarden name with a copy button and its description; for `random` keys, `openssl rand -hex 32 | tr -d '\n' | pbcopy`. A vault link from an optional `BITWARDEN_VAULT_URL` (default `https://vault.bitwarden.com`). **Created** and **Declined**, the latter with a choice of reasons (wrong keys, not now, use a handoff, other) and no text box. No input field anywhere. Each description is shown as the agent's words.
- `transcript.ts` handles the `secret_request` and decision events. It follows the Phase 5 look: amber while it needs me, folded once decided.
- Acceptance: RTL tests for both stages' POST bodies, a check that the card has no value input, a usable layout at 390px, and a preview state with screenshots.
- As built:
  - The vault link comes from `BITWARDEN_VAULT_URL`, read at startup. It must be https, with no user and no query; a path and a fragment are allowed, because the web vault routes by fragment. `GET /api/me` returns it as `vaultUrl`, and the SPA uses it only if it is https.
  - **Agent text is never shown as the server's words.**
    - Repo, branch, path, names, key names, reasons and error text show any character outside printable ASCII as an escape. A git branch can hold bidi or homoglyph characters.
    - Reasons are cut to 200 characters and shown in monospace.
    - Descriptions read "The agent says: “…”", inside `<bdi>`, with control and format characters escaped.
  - **The check quotes the file's own text.** `internal/secrets/check.go` puts YAML values, and keys that are not short identifiers, into reasons as `QuoteToASCII`, cut to 80 characters. That covers unknown ExternalSecret fields, kustomization fields and resources. Before, YAML escapes could put bidi characters or newlines into a reason.
  - **The generate command is shown only for an own-class random key.** `kind` is the agent's choice, and the re-check doesn't compare it. A key that needed approval and is marked random gets a warning that it may already hold a live credential, and no command.
  - Each key shows its store. The card says to use only its buttons and link, and never to paste a value into the chat.
  - The request_secret tool call is hidden once it raised a card. A refused call stays visible.
  - **Review passes** (adversarial, then a fresh general-purpose review):
    - after Approve, the buttons stayed disabled (fixed: `sending` resets on success);
    - random over a live credential (command only for own keys);
    - unquoted YAML text in reasons (quoted on the server, escaped in the SPA);
    - the store wasn't shown (shown now);
    - the two events use different `id`s (`requestId` vs the request id; tests pin both);
    - fragments in the vault URL (allowed).
  - Residuals:
    - The Composer and the handoff output box are free text by design.
    - If `deliver` fails after the commit, the card folds; the user bubble shows "Not delivered", as with handoffs.

#### 6.4 Merge watch and `SecretSynced` (controller)
- The reconcile loop polls the branch PR of each `created` request (`BranchPR`, about every 60s, configurable).
- On merge it marks the row and queues "PR #N merged: confirm ExternalSecret <ns>/<name> is SecretSynced with kubectl and report" (naming every ExternalSecret in the file), which starts or resumes the session. If the merged file differs from the one at `checked_commit`, the message says so. A PR closed without merging ends the watch quietly.
- Acceptance: manager tests with a fake GitHub (merged gives one message; open gives none; closed gives none) and a test that a restart doesn't send the message twice.
- As built (`internal/secretwatch`, `github.Client.MergedPR`, store `WatchedSecrets` / `NotifySecretSynced`):
  - **Polling:** every 2 minutes. Cards are grouped by (repo, branch), with one GitHub call per branch, at most 25 branches a tick, newest first.
  - **What counts as a merge:** only a PR merged **into the default branch**, at or after the card was raised.
    - An agent can open its PR into, or retarget it to, an `agent/` branch it pushes, and GitHub then calls the PR merged. Agents can never push the default branch, so a merge into it is one only I made.
    - `MergedPR` lists up to 30 closed PRs from the head into the default branch, so a newer PR doesn't hide the merge.
  - **The merged file:** read at the merge commit and hashed against the card's digest. The re-check on Created guaranteed the file at `checked_commit` had that digest.
    - A different hash, or a missing file, adds a "changed" note.
    - A read error is retried for an hour after the merge, then sent as "could not compare".
    - Only the card's file is compared. No note means silence, not a claim about the whole PR.
  - **The message** uses only minted or validated fields (card id, repo, path, PR number, namespace and names). It says Flux applies the merge within its interval, so the agent should wait and check again.
  - **Once only:** a conditional `created → synced_notified` UPDATE, the message and a `secret_synced` event in one transaction. A second tick or a restart gets `ErrSecretState`.
  - **Session first:** `Ensure` runs before that transaction, so a session that can't start leaves the card `created` for the next tick.
  - **Audit:** kind `secret`, actor `agent-hub`, decision `synced_notified`.
  - **The owner approved a change to the plan:** a PR closed without merging doesn't end the watch. Every card stops being polled 30 days after Created, quietly. That also covers a reopened PR, or a new PR from the same branch.
  - **Review passes** (adversarial, then a fresh general-purpose review), each with its fix:
    - a fake merge via an `agent/` base → default branch only;
    - a decoy or follow-up PR hiding the merge → list closed PRs;
    - a merge before Created → since the raise;
    - Flux timing → the message says wait;
    - GitHub quota → grouping and caps;
    - a NULL `decided_at` scan → `CreatedAt` only;
    - `message_id` → kept as the Created answer's.
  - Residuals:
    - Two Created cards on one file each get a message.
    - Other files in the PR are left to PR review.
    - `Ensure` can evict an idle session, as resume does.

#### K1 Deploy and teach the flow (k3s-cluster; after the 6.4 release)
- Both image digests, and `BITWARDEN_VAULT_URL` in the deployment env if wanted. No new secrets or RBAC.
- `/add-secret` (and CLAUDE.md if needed): from an agent-hub session, write the ExternalSecret, push, open a draft PR, call `request_secret`, and leave draft only after Created.

- Acceptance:
  - An agent adding a new app to k3s-cluster writes the ExternalSecret and raises a card; I create the values in Bitwarden from my phone; after merge the agent reports the ExternalSecret `SecretSynced`.
  - An ExternalSecret reading `shared.*`, another namespace's key, or `bitwarden-cloudflare` raises an approval card and stays blocked until I decide.
  - A test proves the secret API accepts no value field.

### Phase 7: Audit and notifications
- An audit log page with filters (thread, repo, kind, decision, date), a per-thread timeline, and JSON export. Structured logs also go to Loki.
- ntfy notifications.
- (The PWA manifest, mobile layout pass and UI screenshots moved to Phase 5.)
- Acceptance: any agent action can be traced from the audit page to its turn and transcript.

### Phase 8: Multi-agent orchestration
- The lead agent gets MCP tools `spawn_worker(repo, task)`, `send_to_worker`, `wait_for_workers` and `get_worker_result`. Each worker is a child thread with its own pod and PVC, visible and steerable in the UI. Workers report back through the controller.
- Caps on worker count and depth; workers inherit the capability policy.
- Acceptance: a cross-repo task (for example "bump X in repo A and update its consumer in repo B") completes with two workers and a lead summary.

### Later phases (not planned in detail yet)
- **9. Webhooks:** a public `/webhooks/github` endpoint via a Tailscale Funnel ingress (the same pattern as the Flux webhook), HMAC-verified. Automatic PR review on tracked repos, guided by a per-repo review guide (e.g. `.claude/review.md`).
- **10. Scheduled tasks:** cron automations, starting with the job-search skill. This needs the jobspy/jobsync MCPs to be reachable from pods.
- **11. Renovate CI fixer:** investigate Renovate PRs with failing CI and push fixes to the `renovate/*` branch, pre-approved for that automation.

## Process notes
- At implementation start, copy this plan into the new repo as `docs/plans/agent-hub/plan.md` with a `progress.md`, per your planning rules. Mirror the k3s-cluster parts into `k3s-cluster/docs/plans/`.
- Each phase is one or more PRs following the branch → PR workflow. Never merge.
- Tests: Go unit tests and embedded-postgres store tests (as in medic), table-driven policy tests for github-proxy, agent-host tests against a mocked SDK, and Playwright smoke tests for the SPA.

## Verification (end-to-end, per phase)
- Unit and integration: `make test lint` (Go), `npm test` / `vitest` (SPA, agent-host), and the github-proxy policy table tests.
- Cluster: the k3s-cluster CI checks (kubeconform, kube-linter, image digests); Flux reconciles; pods admitted under PSS restricted.
- Live: from a phone, create a thread `@k3s-cluster`, ask for a small change, approve the plan, interrupt once, resume, and confirm the PR opens. Then try a merge or delete and confirm it is refused and audited. Check the token never appears in pod env or files (if the proxy approach succeeds).
