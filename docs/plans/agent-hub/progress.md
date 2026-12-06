# Progress: agent-hub

## Current Status: In Progress

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 0. Spike: SDK in a restricted pod | In Progress | 2026-12-06 | All 13 checks run on the cluster (`spike-findings.md`); token decision made: controller-side credential proxy. Plan updates pending |
| 1. Skeleton and deploy | Not Started | — | — |
| 2. Session runtime and chat | Not Started | — | — |
| 3. Guardrails and credential isolation | Not Started | — | — |
| 4. Claude Code parity | Not Started | — | — |
| 5. In-UI secret entry | Not Started | — | — |
| 6. Audit and mobile polish | Not Started | — | — |
| 7. Multi-agent orchestration | Not Started | — | — |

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
- 2026-12-06: All 13 spike checks run on the cluster, `direct` then `proxy`. Decision: controller-side
  credential proxy with per-session bearer tokens. Plan changes to fold in: the sandbox dataset maps
  NFS users to uid 1000, not root; `tini` as PID 1; a git bot identity per session; nested repos'
  skills/CLAUDE.md are not discovered natively, so keep the symlink + `@import` approach, but name
  autocomplete entries by directory, and restart the query with `resume` when a repo is added; a
  running-tasks panel and agent-initiated turns; queued-message UI; AskUserQuestion card; usage from
  `rate_limit_event`; hub settings override agent-config (`autoMode`, plugins). The spike pod is still
  running on the `proxy` overlay; delete the `agent-hub-spike` namespace when done.
