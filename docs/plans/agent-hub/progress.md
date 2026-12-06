# Progress: agent-hub

## Current Status: In Progress

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 0. Spike: SDK in a restricted pod | In Progress | 2026-12-03 | Spike code and manifests in `spike/`; checks not yet run on the cluster |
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
