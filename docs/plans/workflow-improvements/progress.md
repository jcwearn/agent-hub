# Progress: Workflow improvements

## Current Status: In Progress

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 1. Merged button | Complete | 2026-12-10 | #75. Merge kind on handoff cards (migration 0016), await_merge tool, GitHub check before answering |
| 2. Context and usage meter | In Review | 2026-12-10 | Header pill + popover, computed client-side from stored SDK events; no backend change |
| 3. New session per plan | Not Started | — | — |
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
Phase 3 is next.
