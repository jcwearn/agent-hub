# Progress: agent-hub

## Current Status: In Progress

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 0. Spike: SDK in a restricted pod | Not Started | — | Waiting on a dedicated Claude token (see handoff notes) |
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
  and keep it out of git until the spike namespace's SOPS secret exists.
- Next: Phase 0 spike: a throwaway agent-host (TypeScript, Claude Agent SDK) in `spike/`, run in a
  PSS-restricted pod in a throwaway namespace. Record the findings in `docs/plans/agent-hub/spike-findings.md`.
