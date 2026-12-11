# Plan: Thread cleanup

## Context
Most threads in the cluster were acceptance tests or throwaway work, and
seven of them held session pods for days. Each of those turns was parked on a
permission card nobody answered. The reaper stopped only `idle` sessions, and
a turn waiting on a card counts as `running`. There was also no way to delete
a thread.

## Phases

### Phase 1: Soft delete, restore, purge
- Migration 0017: `threads.deleted_at` and an index on `events.turn_id` (for
  the purge's FK checks).
- Every thread query skips deleted threads. `CreateSession` inserts through
  `SELECT … WHERE deleted_at IS NULL FOR KEY SHARE`, so no session starts on
  a deleted thread, even one being deleted at that moment. `AppendEvent`
  refuses late writes.
- `DELETE /api/threads/{id}` stops the session, then soft-deletes.
  `GET /api/threads/deleted` and `POST /api/threads/{id}/restore` undo it.
  Audit kinds: `thread.delete`, `thread.restore`, `thread.purge`.
- The hourly GC purges threads deleted more than `THREAD_PURGE_AFTER`
  (168h) ago, at most 20 per pass and outside the manager's lock. A deleted
  thread keeps its workspace until it is purged.
- UI: "Delete thread" in the More menu; "Recently deleted" in the sidebar.
- Files: `internal/store/{deletes,threads,sessions,events,resume,secrets,titles,agentrefs}.go`,
  `internal/sessions/manager.go`, `internal/server/{deletes,chat}.go`,
  `cmd/agent-hub/main.go`, `web/src/{App,components/Sidebar,components/chat/SessionBar,components/chat/ChatView,lib/api}.tsx?`.
- Acceptance: the fail-closed store test, a race test against a delete in
  flight, purge tests, and API and UI tests. After deploy, threads 1–30 are
  deleted and their pods are gone.

### Phase 2: Stop stalled sessions
- Stop a `running` session that has stored no sdk or permission event since
  it started, for `SESSION_STALL_TIMEOUT` (1h). This covers both a card
  nobody answers and a host that hangs. Real work stores progress events
  every 30s or less.
- Files: `internal/store/sessions.go`, `internal/sessions/{manager,metrics}.go`,
  `cmd/agent-hub/main.go`.
- Acceptance: store query tests, including a stale card from an earlier
  session that must not count, and manager tests.
