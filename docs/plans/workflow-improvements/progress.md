# Progress: Workflow improvements

## Current Status: Complete

| Phase | Status | Updated | Notes |
|-------|--------|---------|-------|
| 1. Merged button | Complete | 2026-12-10 | #75. Merge kind on handoff cards (migration 0016), await_merge tool, GitHub check before answering |
| 2. Context and usage meter | Complete | 2026-12-10 | #76. Header pill + popover, computed client-side from stored SDK events; no backend change |
| 3. New session per plan | Complete | 2026-12-10 | `session/new` API + host frame, menu item, transcript divider, "Start in a fresh session" box on the plan card, ticked by default at ≥50% context. #77 |
| 4. Token streamlining | Complete | 2026-12-10 | #78. Workspace CLAUDE.md context guidance; SDK settings autoCompactWindow 200k, bashOutputMaxChars 12k; Read/MCP output caps 15k tokens. Numbers still to measure |
| 5. Screenshots in the session pod | Complete | 2026-12-11 | #79. Chromium headless shell in the session image (+624 MB: 1.75 → 2.37 GB); `attach_screenshot` tool; screenshots render in the transcript |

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

Phase 4 (`feat/token-streamlining`): checked against the pinned SDK 0.3.337
(`sdk.d.ts` and the bundled CLI binary), not guessed:
- `Options.settings` takes an inline `Settings` object. main.ts passes
  `autoCompactWindow: 200_000` (tokens) and `bashOutputMaxChars: 12_000`
  (default 30000, clamps 4000-128000; longer output goes to a file with a preview).
- Env defaults in main.ts, overridable by the pod's env:
  `CLAUDE_CODE_FILE_READ_MAX_OUTPUT_TOKENS=15000`, `MAX_MCP_OUTPUT_TOKENS=15000`.
- Not used: `taskOutputMaxChars` (deprecated, no effect) and
  `AgentDefinition.autoCompactWindow` (subagents only).
- Workspace CLAUDE.md (`workspace.ts`) now tells the agent to use
  Read/Grep/Glob over Bash reads, narrow git output, and use Explore subagents
  for broad searches.
No Helm or image change was needed.

Still to measure (needs a deployed pod): run one comparable plan step before
and after this change and, from the usage meter popover (`transcript.usage`),
record peak `context` and summed cache read for each. Baseline from the
analysed Phase 6 thread: context 23k to 366k, about 40M cache read over 12
turns. If 200k compacts too often for multi-PR plans, raise
`autoCompactWindow` in main.ts.

Phase 5 (`feat/pod-screenshots`):
- Image: an early layer after the apt layer runs
  `playwright-core@1.65.2 install --with-deps --only-shell chromium` into
  `/opt/ms-playwright` (`PLAYWRIGHT_BROWSERS_PATH`). `ARG PLAYWRIGHT_VERSION`
  must match the root `package-lock.json`; `src/screenshot.test.ts` checks.
- `scripts/ui-screenshots.mjs` uses that build when `PLAYWRIGHT_BROWSERS_PATH`
  is set, with `--disable-dev-shm-usage` (the pod has no /dev/shm mount).
  `CHROME_PATH` and the local `channel: 'chrome'` default are unchanged.
- `attach_screenshot({ path })` returns the image as its own MCP result. The
  relay already stores SDK messages, so no new frame or server path. The gate,
  `readWorkspaceImage` in `screenshot.ts`: resolve under realpath(WORKSPACE),
  refuse any `.home` or `.git` component, lstat every component (no symlinks),
  open with O_NOFOLLOW, fstat a regular file ≤ `maxImageBlock`, sniff
  PNG/JPEG/GIF/WebP magic bytes. Known limits: a hard link or a parent-dir
  swap race can get past the path checks; the sniff and size cap still hold,
  and the agent already has a shell that reads its own workspace.
- Web: `transcript.ts` keeps image blocks only for attach_screenshot, only
  the four types, base64 only, ≤ the same size; the tool renders as a
  `<figure>` outside step groups. Preview state `screenshot`.
- Workspace CLAUDE.md tells agents to attach screenshots and embed a
  `screenshots/pr-N` branch in the PR body.
Still to check in a deployed pod: that `MAX_MCP_OUTPUT_TOKENS=15000` doesn't
truncate a multi-MB PNG (it appears to count an image as a flat ~1600 tokens).

### Fix: usage meter in the cluster (2026-12-11, `fix/usage-meter`)
The meter showed `ctx — · plan —` in the cluster. Two causes, both found in
the stored events:
- No `rate_limit_event` was ever stored. Session pods reach the API with
  `ANTHROPIC_AUTH_TOKEN` through the credproxy, so the CLI doesn't act as a
  subscriber and never emits one. The credproxy now reads the
  `anthropic-ratelimit-unified-{5h,7d}-{utilization,reset,status}` headers on
  every response (names taken from the bundled CLI) and serves the last
  snapshot at `GET /api/usage/plan`. `UsageMeter` fetches it on mount, every
  minute, on focus and when opened; it wins over any `rate_limit_event`.
- Cost, window and cache totals came only from `result`, which arrives only
  when a turn ends. Cache totals are now summed from main-thread assistant
  messages, deduped by `message.id` (the SDK repeats one API message's usage
  on each content block, back to back). Cost and window still need a result;
  until then the popover says so. Result `usage` is per-turn, as Phase 2
  hoped, but is no longer used.
Seen while checking, not fixed: threads 27–29 have turns stuck `running`
since 2026-12-08/09 with no result.
