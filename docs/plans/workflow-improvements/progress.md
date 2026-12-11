# Progress: Workflow improvements

## Current Status: In Progress

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 1. Merged button | Complete | 2026-12-10 | #75. Merge kind on handoff cards (migration 0016), await_merge tool, GitHub check before answering |
| 2. Context and usage meter | Complete | 2026-12-10 | #76. Header pill + popover, computed client-side from stored SDK events; no backend change |
| 3. New session per plan | In Review | 2026-12-10 | `session/new` API + host frame, menu item, transcript divider, "Start in a fresh session" box on the plan card, ticked by default at ≥50% context |
| 4. Token streamlining | Not Started | — | — |
| 5. Screenshots in the session pod | Not Started | — | Chromium goes in the default image (decided 2026-12-10) |

## Handoff Notes
Plan written from an analysis of one long Phase 6 thread.

Phase 1 (`feat/merged-button`): a merge card is a handoff card with
`kind = 'merge'` and a repo. Every field on it comes from the agent, so the
Merged answer fails closed unless all of these hold:
- the repo is in the registry
- the branch is one this thread's agent pushed (agent_refs)
- GitHub's `MergedPR` shows a PR from that branch merged into the repo's
  default branch since the card was raised (with 10 minutes of clock skew)

A PR retargeted at another branch, an old merge on a reused branch, and
another thread's branch are all refused. "Not yet" needs no check, and its
reason is fenced as data. The card links `why` only when it is a
github.com pull request URL.

Not done: auto-answering the card when the header's PR poller sees the merge.

Phase 2 (`feat/usage-meter`): the relay already stores every SDK message,
`result` included, so `transcript.ts` folds a `usage` object from them:
- context = input + cache read + cache creation of the last main-thread
  assistant message (subagent messages are already dropped by `sdk()`)
- window = the largest `modelUsage[*].contextWindow` on the last result
- cache read/write = summed over results' `usage`
- cost = `total_cost_usd`, which is cumulative per SDK query; a drop is read
  as a new query and added on top
`UsageMeter.tsx` renders the pill and popover; plan windows moved there from
the More menu. Not yet checked against a real stored `result` event: confirm
that result `usage` is per-turn (not cumulative) or the cache totals overcount.

Phase 3 (`feat/new-session`): `POST /api/threads/{id}/session/new` sends a
`new_session` down frame. The host forgets the session id (deletes
`session-id`; `session-cwd` stays, so the new session starts in the same
directory), closes the query, and the next one starts without `resume`,
keeping queued messages. The handler then appends a `session` event with
`state: 'new'`, which the transcript folds into a divider and uses to reset
`usage.context` (cost and cache totals carry on). It needs a connected host
(409 otherwise), so the menu item shows only while the session is running or
idle. Ownership: the route uses `withChat` like every other thread route, which
checks only that the thread exists. agent-hub is single-user for now, so a
per-user check is deferred until it is needed.

The plan card has a "Start in a fresh session" checkbox above the usual
approve buttons, ticked by default once context/window ≥ 0.5 (`FRESH_AT` in
`cards.ts`) and overridable either way. With it ticked, any approve button
denies the plan with `FRESH_DENY` (the card shows that as "Plan approved in a
new session"), sets the mode that button names, calls `session/new`, then sends the plan plus a pointer to its
progress.md (the `docs/plans/*/progress.md` path named in the plan, or a
generic pointer) as the first message. Preview states: `plan-fresh`,
`new-session`.
Phase 4 is next.
