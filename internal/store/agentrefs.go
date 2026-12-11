package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// RecordAgentRef records that thread created ref (refs/heads/agent/...) in
// repo (owner/name). Recording it again moves it to thread: the policy lets
// that happen only when the ref had no owner or was already thread's.
func (s *Store) RecordAgentRef(ctx context.Context, repo, ref string, threadID int64) error {
	_, err := s.pool.Exec(ctx, `
		INSERT INTO agent_refs (repo, ref, thread_id) VALUES ($1, $2, $3)
		ON CONFLICT (repo, ref) DO UPDATE SET thread_id = EXCLUDED.thread_id, created_at = now()`,
		strings.ToLower(repo), ref, threadID)
	if pgCode(err) == "23503" {
		return ErrNotFound
	}
	return err
}

// AgentRefOwner is the thread that created ref in repo, if one did.
func (s *Store) AgentRefOwner(ctx context.Context, repo, ref string) (threadID int64, ok bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT thread_id FROM agent_refs WHERE repo = $1 AND ref = $2`,
		strings.ToLower(repo), ref).Scan(&threadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	return threadID, err == nil, err
}

// AgentRef is a ref a thread created.
type AgentRef struct {
	Repo string
	Ref  string
}

// ThreadAgentRefs returns the refs the thread created, oldest first.
func (s *Store) ThreadAgentRefs(ctx context.Context, threadID int64) ([]AgentRef, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT repo, ref FROM agent_refs WHERE thread_id = $1 ORDER BY created_at, repo, ref`, threadID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[AgentRef])
}

// ThreadRef is a ref a thread created, with the thread's title.
type ThreadRef struct {
	ThreadID    int64
	ThreadTitle string
	Repo        string
	Ref         string
}

// RecentAgentRefs returns the refs created by threads active within the
// last since, newest thread first.
func (s *Store) RecentAgentRefs(ctx context.Context, since time.Duration) ([]ThreadRef, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.title, r.repo, r.ref FROM agent_refs r JOIN threads t ON t.id = r.thread_id
		WHERE t.updated_at > now() - make_interval(secs => $1) AND t.deleted_at IS NULL
		ORDER BY t.updated_at DESC, t.id DESC, r.created_at, r.repo, r.ref`, since.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ThreadRef])
}
