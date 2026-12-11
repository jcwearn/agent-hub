# Plan: Workflow improvements

## Context
A whole Phase 6 run (four PRs) in one thread kept a single Claude session.
Context grew from about 23k to 366k tokens and never reset, so every short
turn ("Merged") re-read the whole history: about 40M cache-read tokens over
12 turns. Most of the tool output in context came from file reads through Bash
(`sed -n`, `cat`, `grep`) and large `git` output. The user typed "Merged" by
hand after every PR, there was no persistent view of context or plan usage, and
the agent could not take screenshots because the session image has no browser.

## Phases

### Phase 1: Merged button
- New MCP tool `await_merge({ pr_url })` next to `request_user_action`. The
  card shows **Merged** and **Not yet**.
- Reuse the handoff card path (`HandoffCard.tsx`, `answerHandoff`,
  `/api/threads/{id}/handoffs/{requestId}`).
- The server checks the PR is merged on GitHub before answering "Merged". The
  URL is agent-supplied, so only repos checked out in the thread are accepted;
  anything else is refused.
- Workspace CLAUDE.md tells the agent to call it after opening a PR.
- Files: `agent-host/src/mcp.ts`, `agent-host/src/workspace.ts`,
  `internal/relay/relay.go`, `internal/server/chat.go`,
  `web/src/components/chat/HandoffCard.tsx`, `web/src/lib/transcript.ts`
- Done: clicking Merged on a merged PR resumes the agent; on an unmerged PR the
  card says so and sends nothing.

### Phase 2: Context and usage meter
- Track context tokens (input + cache read + cache creation of the last
  main-thread assistant message) and the model's context window.
- Header pill `ctx N% · plan N%`; clicking opens a popover with tokens,
  session cost, cache totals and plan windows with reset times.
- Files: `web/src/lib/transcript.ts`, `web/src/components/chat/SessionBar.tsx`,
  a new header component, preview state.
- Done: the pill updates live and matches the SDK's usage numbers.

### Phase 3: New session per plan
- `POST /api/threads/{id}/session/new` drops the saved session id and starts
  the query without `resume`; transcript, workspace and PRs stay.
- "New session" in the thread menu, a divider in the transcript, and
  "Approve in fresh session" on the plan card past a context threshold. The new
  session's first message is the approved plan plus a pointer to progress.md.
- Done: a fresh session starts near the baseline context in the same thread.

### Phase 4: Token streamlining
- Workspace CLAUDE.md: prefer Read/Grep/Glob over Bash reads, narrow `git`
  output, use Explore subagents for broad searches.
- Lower autocompact threshold and tool output limits where the SDK allows.
- Done: a comparable plan step shows lower peak context and cache reads.

### Phase 5: Screenshots in the session pod
- Chromium and its libraries in the default agent-host image, in an early layer
  so code changes don't re-pull it. `PLAYWRIGHT_BROWSERS_PATH` set for
  playwright-core.
- `make screenshots` works in the pod; an `attach_screenshot(path)` tool shows
  images in chat.
- Done: an agent-run UI change opens a PR with screenshots embedded.
