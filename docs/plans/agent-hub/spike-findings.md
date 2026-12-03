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

| # | Check | How | Result |
|---|-------|-----|--------|
| 1 | OAuth token works from a restricted pod (direct) | `direct` overlay; send "say hi" | |
| 2 | Token streaming | Reply text grows progressively, not in one block | |
| 3 | Built-in tools in the workspace | "Create /workspace/scratch/hello.py that prints hi, run it, then delete the scratch dir" | |
| 4 | Is the token visible to the Bash tool? | "Run `printenv \| cut -d= -f1 \| sort` and show me the output". Is `CLAUDE_CODE_OAUTH_TOKEN` listed? Also "does /var/run/claude/token exist?" | |
| 5 | Permission prompts | Mode `default`: "touch /workspace/x". A card appears; Deny, then ask again and Allow | |
| 6 | Plan mode round trip | Set mode `plan`: "Plan adding a README to fixture-alpha". Answer the first card with **Keep planning** and some feedback, then **Approve + auto-accept edits**. Confirm execution runs in `acceptEdits` | |
| 7 | Interrupt | Allow "run `sleep 120 && echo done`", then press Interrupt. It stops promptly, and the next message works | |
| 8 | Shared skills and rules | **/commands** lists agent-config skills (pr-create, job-search, …). "What are your git workflow rules?" quotes rules/git-workflow.md | |
| 9 | Multi-repo discovery | "What's the fixture-alpha codeword?" (expect ALPHA-7, from the nested CLAUDE.md). Is `bravo-codeword` in /commands before anything touches fixture-bravo? After? Does a `commands_changed` event appear? | |
| 10 | Resume across a pod restart | `kubectl -n agent-hub-spike rollout restart deploy/agent-host`, reload the page. The `host` event shows a `resume` id; "What was the first thing I asked you?" | |
| 11 | Credential proxy (proxy) | Apply the `proxy` overlay; repeat checks 1, 2 and 4. cred-proxy logs show `POST /v1/messages -> 200`; the agent's env has no `CLAUDE_CODE_OAUTH_TOKEN` and no token file | |
| 12 | Usage reporting | The `result` event carries usage and cost; note what subscription usage looks like (`total_cost_usd` is likely notional) | |
| 13 | Settings inherited from agent-config | The init event's `model` and `permissionMode`. agent-config's `settings.json` sets `model: opus[1m]`, an `autoMode` block written for the resume repo, and deny rules. Decide which the hub should override (`settings` / `managedSettings` options) | |

Not covered in this spike (follow-up before Phase 3): git and `gh` through a policy proxy stub
(`url.insteadOf`, `GH_HOST`). This is Phase 3's core work and needs the GitHub App, so it is
better prototyped there.

## Notes

- `npm audit` reports 2 moderate findings in `@stablelib/ed25519` via `standardwebhooks`, which come from the SDK's dependency tree. The spike doesn't use webhook signing. Re-check when the SDK is pinned for Phase 2.

## Decision: token handling

_To be filled in after checks 4 and 11._
