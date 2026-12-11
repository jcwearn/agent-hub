# Progress: Thread cleanup

## Current Status: In Progress

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 1. Soft delete, restore, purge | Complete | 2026-12-11 | #86 |
| 2. Stop stalled sessions | In Review | 2026-12-11 | #87, `SESSION_STALL_TIMEOUT` (1h) |

## Handoff Notes
Phase 1 follows the reviewed design in plan.md. Two fresh reviews found no
gate bypass. Accepted: a few inserts with no thread filter (`RaiseHandoff`,
`RequestApprovals`, `AddThreadRepos`, `CreateAttachment`, `RecordAgentRef`)
can land in the seconds after a delete. They leave inert rows: no session can
start, and nothing can be approved or stored as an event. The purge removes
them. A restore expires grants approved before the delete, and doesn't bring
back a pending usage-limit resume.

After Phase 1 deploys: delete threads 1–30 from the UI and keep 31 and 32.
Check that the `session-{20,23,25..29}-*` pods are gone. The test branches
`agent/phase3-acceptance`, `agent/phase-4-acceptance-check` and
`agent/multi-repo-acceptance` stay on GitHub until deleted by hand.
