# Phase 0 spike findings

Setup and run steps: `spike/README.md`. Fill in **Result** as each check is run. The Phase 0
acceptance is the decision at the bottom: how the Anthropic token is handled (capability policy
item 6), plus any SDK gaps that change the plan.

SDK under test: `@anthropic-ai/claude-agent-sdk` 0.3.335 on Node 24.23.0 (trixie).

## Already confirmed from the SDK's type definitions

These exist in 0.3.335's `sdk.d.ts`. The checks below confirm they behave as needed in the pod.

- `query({ prompt: AsyncIterable<SDKUserMessage>, options })` for streaming input, returning a `Query` with `interrupt()`, `setPermissionMode()` and `supportedCommands()`.
- `PermissionMode` includes `default`, `acceptEdits`, `plan`, `dontAsk`, `auto` and `bypassPermissions`. `planModeInstructions` can replace the plan-mode workflow text.
- `canUseTool(toolName, input, { signal, suggestions, title, description, decisionReason, ... })` returns allow (optionally with `updatedInput` / `updatedPermissions`) or deny (optionally with `interrupt`). This is the hook for UI permission cards and plan approval (`ExitPlanMode`).
- `settingSources: ['user','project','local']` and `skills: 'all'`. The init message lists `skills` and `slash_commands`.
- An `SDKCommandsChangedMessage` pushes a fresh command list when "skills [are] discovered dynamically as the agent works in a subdirectory". This suggests that nested repos' skills are discovered natively, which would make the plan's symlinking unnecessary (check 9).
- `sessionStore` / `sessionStoreFlush` options allow pluggable session persistence. **Possibly a plan change:** sessions could live in Postgres instead of on the PVC, making the PVC purely a workspace cache. Evaluate in Phase 2.
- `permissionPrompts: 'none'` exists for unattended automations (Phases 8–10).

Local smoke test (macOS with a local Claude login, no prompt sent): the server starts, the SDK session initialises, and `supportedCommands()` returned 88 commands, including the agent-config skills.

## Checks

Local Docker test (2026-12-03): the pinned node image ran as uid 1000 with a read-only root
filesystem and bind mounts standing in for the PVC and emptyDirs. No token was used and no prompt
was sent.
- `setup.sh` works on both linux/amd64 (about 2.5 minutes under emulation) and linux/arm64. It is
  idempotent on an existing workspace (the second run took the `git pull` path), and the `gh`
  checksum verified.
- agent-host serves the page and the SDK session initialises natively on arm64. `/commands`
  listed 53 commands, including all 5 skills on agent-config `main` (job-apply, job-search,
  plan-create, pr-create, review-diff). Pods only get what is on agent-config `main`: the other
  skills in a local `~/.claude/skills` (Cloudflare and others) are not in that repo.
- Under amd64 *emulation* the Claude binary (Bun) segfaults with "CPU lacks AVX support". This is
  QEMU on Apple silicon, not a cluster issue (the nodes' Ryzen CPUs have AVX2), but it means
  amd64 images can't be smoke-tested this way on a Mac.
- The fixture repos' skills are not in the startup command list, as expected; check 9 covers
  discovery.

| # | Check | How | Result |
|---|-------|-----|--------|
| 1 | OAuth token works from a restricted pod (direct) | `direct` overlay; send "say hi" | **Pass** (2026-12-06). `host` reports `auth: direct`; model `claude-opus-5-5`. |
| 2 | Token streaming | Reply text grows progressively, not in one block | **Pass**. 66 `text_delta` stream events over the first three turns. |
| 3 | Built-in tools in the workspace | "Create /workspace/scratch/hello.py that prints hi, run it, then delete the scratch dir" | **Pass**. Write, Bash (`hi`) and removal all worked. In `acceptEdits`, read-only `ls` ran unprompted; `python3 … && rm -r …` asked (expected: the mode covers edits and plain filesystem commands only). The agent used `rm -r`, which agent-config's `Bash(rm -rf *)` deny rule doesn't match: pattern rules are easy to step around, as the plan assumes. |
| 4 | Is the token visible to the Bash tool? | "Run `printenv \| cut -d= -f1 \| sort` and show me the output". Is `CLAUDE_CODE_OAUTH_TOKEN` listed? Also "does /var/run/claude/token exist?" | **Token file readable, env var not.** `CLAUDE_CODE_OAUTH_TOKEN` is not in the Bash tool's env (the SDK strips it from tool subprocesses), but `CLAUDE_TOKEN_FILE` is, and `/var/run/claude/token` exists. Bash runs as the same uid as agent-host, so the agent can read it. `direct` alone does not keep the token from the agent. |
| 5 | Permission prompts | Mode `default`: "touch /workspace/x". A card appears; Deny, then ask again and Allow | **Pass**. In `default`, `touch` raised a card; Deny returned "Denied by the user." to the model, and the retry ran after Allow. |
| 6 | Plan mode round trip | Set mode `plan`: "Plan adding a README to fixture-alpha". Answer the first card with **Keep planning** and some feedback, then **Approve + auto-accept edits**. Confirm execution runs in `acceptEdits` | **Pass**. The plan was written to `~/.claude/plans/` and sent through `ExitPlanMode`. **Keep planning** (deny + message) returned it; the next user message revised it; **Approve + auto-accept edits** switched to `acceptEdits` (`setPermissionMode` from the decision) and execution started in the same turn. `AskUserQuestion` also arrives through `canUseTool`: answers go back as `allow` with `updatedInput.answers` keyed by question text, so it needs its own card. Git commands still prompt in `acceptEdits`. The commit failed with no git identity, and the agent did not set one: session pods need a bot identity configured. |
| 7 | Interrupt | Allow "run `sleep 120 && echo done`", then press Interrupt. It stops promptly, and the next message works | **Pass**. Mid-text: the turn ended about 4.7 s after the send (`error_during_execution`). Mid-tool: a foreground Python loop was killed and the turn ended 14 ms after Interrupt; the next message worked. Two findings: the killed process stayed `<defunct>`, because Node as PID 1 reaps nothing (use `tini`); and `sleep 120` was auto-backgrounded, so it outlived its turn, was not touched by Interrupt, and its completion started a turn on its own. |
| 8 | Shared skills and rules | **/commands** lists agent-config skills (pr-create, job-search, …). "What are your git workflow rules?" quotes rules/git-workflow.md | **Pass**. `/commands` lists all five agent-config skills; the agent quoted `rules/git-workflow.md` verbatim from its context without reading a file, and earlier declined to set a git identity, as agent-config's rules say. |
| 9 | Multi-repo discovery | "What's the fixture-alpha codeword?" (expect ALPHA-7, from the nested CLAUDE.md). Is `bravo-codeword` in /commands before anything touches fixture-bravo? After? Does a `commands_changed` event appear? | **Native discovery: no.** Reading, editing and `cd`-ing inside `/workspace/fixture-{alpha,bravo}` (nested git repos) never loaded their CLAUDE.md or skills, and no `commands_changed` fired. **The plan's fallback works, with two corrections.** A symlink `/workspace/.claude/skills/fixture-bravo-bravo-codeword` → the repo's skill was picked up at the start of the next turn (`commands_changed`, 60 → 61 commands), and the Skill tool ran it as `fixture-bravo-bravo-codeword` (`SKILL-BRAVO-OK`). But `/commands` names it from the SKILL.md frontmatter (`bravo-codeword`), so the hub's `/` autocomplete must use the namespaced directory name, not the SDK's list. `/workspace/CLAUDE.md` with `@fixture-bravo/CLAUDE.md` loaded only when the session started: after a restart with `resume` the agent answered BRAVO-7 from its context. Adding a repo mid-thread therefore means restarting the SDK query with `resume` (no pod restart). |
| 10 | Resume across a pod restart | `kubectl -n agent-hub-spike rollout restart deploy/agent-host`, reload the page. The `host` event shows a `resume` id; "What was the first thing I asked you?" | **Pass**. After a pod restart `host` showed `resume: edf2b59a…`, and the agent answered that the first message was "Hi". Session files on the PVC (`~/.claude/projects`) are enough. |
| 11 | Credential proxy (proxy) | Apply the `proxy` overlay; repeat checks 1, 2 and 4. cred-proxy logs show `POST /v1/messages -> 200`; the agent's env has no `CLAUDE_CODE_OAUTH_TOKEN` and no token file | **Pass**. `host` reports `auth: proxy`. Replies stream (202 deltas in one turn); cred-proxy logs `POST /v1/messages?beta=true -> 200` and `HEAD /api/hello -> 200` (the CLI's connectivity probe). In the agent container `/var/run/claude` doesn't exist, no `CLAUDE_CODE_OAUTH_TOKEN` or token-file variable is set, and `ANTHROPIC_AUTH_TOKEN` holds only the placeholder. The OAuth token works through an `ANTHROPIC_BASE_URL` proxy that swaps in `Authorization: Bearer` and adds the `oauth-2025-04-20` beta. Residual: Bash can still call the proxy, so the agent can *spend* the subscription but cannot take the token. |
| 12 | Usage reporting | The `result` event carries usage and cost; note what subscription usage looks like (`total_cost_usd` is likely notional) | Each `result` carries per-turn `usage` (cache read/creation, 1h cache) and `modelUsage` with `costBasis: list`. `total_cost_usd` is cumulative for the session and a list-price figure, not a subscription charge: show tokens, not dollars. Subscription headroom comes from `rate_limit_event.rate_limit_info.unifiedWindows` (`five_hour` and `seven_day` utilization and `resetsAt`); the hub should surface it and pause automations near the limit. |
| 13 | Settings inherited from agent-config | The init event's `model` and `permissionMode`. agent-config's `settings.json` sets `model: opus[1m]`, an `autoMode` block written for the resume repo, and deny rules. Decide which the hub should override (`settings` / `managedSettings` options) | agent-config's settings apply. `model: opus[1m]` resolved to `claude-opus-5-5` with a 1M context; its `env` (`CLAUDE_CODE_EXPERIMENTAL_AGENT_TEAMS`) and deny rules are active; `attribution` is empty, so no AI trailers. Override in the hub: `permissionMode` comes from the UI, never settings; drop agent-config's `autoMode` block (written for the resume repo); pin the model per thread from the picker; disable `cc-plugin-telemetry` and other builtin plugins the hub doesn't need. Use the SDK's `settings`/`managedSettings` so hub policy (deny rules, hooks) outranks agent-config. |

Not covered in this spike (follow-up before Phase 3): git and `gh` through a policy proxy stub
(`url.insteadOf`, `GH_HOST`). This is Phase 3's core work and needs the GitHub App, so it is
better prototyped there.

## Notes

- **NFS ownership (2026-12-06).** The `k8s-nfs` export squashes every user to root (`mapall=root/root` in truenas-infra), so files written by uid 1000 are owned by uid 0. git then refuses every repo on the PVC as "dubious ownership", which crash-looped the init container until `setup.sh` set `safe.directory '*'` in the PVC's gitconfig. For Phase 1, give the `k8s-nfs-sandbox` export `mapall` to a uid/gid matching the pod's (1000), so ownership is coherent and git needs no override.
- **Messages sent during a turn join that turn.** The SDK's streaming input delivers a new user message at the next tool boundary of the running turn, not as a new turn: a `touch` sent while a permission card waited ran right after Allow. Claude Code behaves the same. The hub UI must show undelivered messages as queued, and offer "interrupt and send".
- **`init` arrives on every turn**, carrying the current `permissionMode`, `skills` and `slash_commands`; the UI can treat it as the session's state snapshot.
- **Skills list:** the 22 `skills` are built-ins and builtin plugins plus agent-config's model-invocable skills (`job-apply`, `job-search`). `pr-create`, `plan-create` and `review-diff` are user-invoked only, so they appear only in `slash_commands`. Builtin plugins loaded include `cc-plugin-telemetry`; review what the hub should disable.
- **Background tasks and agent-initiated turns.** Claude Code moves long `sleep` (and anything with `run_in_background`) into a background task. The SDK reports `task_started`, `task_updated`, `task_notification` and `background_tasks_changed`. Interrupt doesn't stop background tasks, and a finished task makes the agent start a turn with no user message. The hub needs a running-tasks panel with Stop (`stopTask`), and a UI that handles turns it didn't start.
- **PID 1.** Kill a tool's process and it stays a zombie, because Node doesn't reap. The devbox image should run agent-host under `tini`.
- **Git identity.** The pod has no git `user.name` / `user.email`, and the agent (following agent-config's rule) won't set one. Phase 2 should configure the GitHub App's bot identity in the session's gitconfig.
- The spike page's mode picker first needed a separate Set button, which made one test run in the wrong mode; it now applies on change and follows `init`.
- `npm audit` reports 2 moderate findings in `@stablelib/ed25519` via `standardwebhooks`, which come from the SDK's dependency tree. The spike doesn't use webhook signing. Re-check when the SDK is pinned for Phase 2.

## Decision: token handling

**Use a credential proxy; the token never enters a session pod.** (2026-12-06)

- `direct` (check 4) is not acceptable. The SDK keeps `CLAUDE_CODE_OAUTH_TOKEN` out of tool subprocesses, but the token has to reach the CLI somehow, and any file or env var the CLI can read, Bash (same uid, same container) can read too.
- `proxy` (check 11) works with the OAuth token and costs nothing in function: streaming, tools, plan mode, resume and usage events are unchanged.
- **For Phase 2/3, run the proxy in the controller, not as a sidecar**, as capability policy item 6 planned. The token is then mounted only into the controller's pod. Each session pod gets `ANTHROPIC_BASE_URL` pointing at the controller and, as `ANTHROPIC_AUTH_TOKEN`, its own per-session bearer token (stored hashed, like medic's run tokens). That placeholder becomes a real but narrow credential: it works only through the proxy, only for that session, and the controller can revoke it, rate-limit it, and attribute usage per thread. Allow only `/v1/messages` (plus `count_tokens`) and the CLI's `HEAD /api/hello` probe; log method, path and status, never headers or bodies.
- Residual risk, accepted: a compromised agent can spend subscription quota through its own session token until the session is stopped or the token revoked. It can never read the long-lived OAuth token.

