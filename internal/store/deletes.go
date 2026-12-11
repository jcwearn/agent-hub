package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"
)

// DeletedThread is a thread that was deleted and can still be restored.
type DeletedThread struct {
	Thread
	DeletedAt time.Time `json:"deletedAt"`
}

// DeleteThread hides a thread and keeps it from acting: every query but the
// restore, the purge and ThreadAny skips it from then on. It fails with
// ErrSessionLive while the thread has a live session (stop it first), and
// drops any pending resume. Locking the row serializes it with
// CreateSession, so a session cannot start on the thread while it goes.
func (s *Store) DeleteThread(ctx context.Context, id int64) (Thread, error) {
	var t Thread
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		t, err = scanThread(tx.QueryRow(ctx,
			`SELECT `+threadColumns+` FROM threads WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id))
		if err != nil {
			return err
		}
		if err := checkNoLiveSession(ctx, tx, id); err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`UPDATE threads SET deleted_at = now(), resume_at = NULL, resume_attempt = 0 WHERE id = $1`, id)
		return err
	})
	return t, err
}

// RestoreThread undoes DeleteThread. Grants approved before the delete
// expire: one decided in a race with the delete must not wait for the
// restored thread. It returns ErrNotFound for a thread that is not deleted.
func (s *Store) RestoreThread(ctx context.Context, id int64) (Thread, error) {
	var t Thread
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		t, err = scanThread(tx.QueryRow(ctx,
			`UPDATE threads SET deleted_at = NULL WHERE id = $1 AND deleted_at IS NOT NULL RETURNING `+threadColumns, id))
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx,
			`UPDATE approvals SET expires_at = now() WHERE thread_id = $1 AND status = 'approved' AND expires_at > now()`, id)
		return err
	})
	return t, err
}

// DeletedThreads lists the deleted threads not yet purged, most recently
// deleted first.
func (s *Store) DeletedThreads(ctx context.Context) ([]DeletedThread, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+threadColumns+`, deleted_at FROM threads WHERE deleted_at IS NOT NULL ORDER BY deleted_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeletedThread{}
	for rows.Next() {
		var d DeletedThread
		if err := rows.Scan(&d.ID, &d.Title, &d.Model, &d.Mode, &d.CreatedBy, &d.CreatedAt, &d.UpdatedAt, &d.DeletedAt); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// PurgeableThreads lists up to limit threads deleted more than olderThan ago,
// longest deleted first.
func (s *Store) PurgeableThreads(ctx context.Context, olderThan time.Duration, limit int) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM threads
		WHERE deleted_at < now() - make_interval(secs => $1) ORDER BY deleted_at, id LIMIT $2`,
		olderThan.Seconds(), limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// purgeOrder is every table that holds a thread's rows, in an order that
// satisfies their foreign keys: rows that reference messages, then events
// before turns, turns before sessions, and the thread last. audit_events is
// not here: the audit log outlives the thread, and its trigger forbids
// deletes.
var purgeOrder = []string{
	"approvals", "handoffs", "secret_requests", "attachments",
	"events", "turns", "messages", "sessions", "thread_repos", "agent_refs",
}

// PurgeThread deletes a thread for good, with every row it holds, if it was
// deleted more than olderThan ago. It returns ErrNotFound when the thread is
// not such a thread (restored meanwhile, say), and ErrSessionLive if a
// session is somehow live.
func (s *Store) PurgeThread(ctx context.Context, id int64, olderThan time.Duration) (Thread, error) {
	var t Thread
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		t, err = scanThread(tx.QueryRow(ctx, `SELECT `+threadColumns+` FROM threads
			WHERE id = $1 AND deleted_at < now() - make_interval(secs => $2) FOR UPDATE`, id, olderThan.Seconds()))
		if err != nil {
			return err
		}
		if err := checkNoLiveSession(ctx, tx, id); err != nil {
			return err
		}
		for _, table := range purgeOrder {
			if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE thread_id = $1`, id); err != nil {
				return err
			}
		}
		_, err = tx.Exec(ctx, `DELETE FROM threads WHERE id = $1`, id)
		return err
	})
	return t, err
}

func checkNoLiveSession(ctx context.Context, tx pgx.Tx, threadID int64) error {
	var live bool
	if err := tx.QueryRow(ctx,
		`SELECT EXISTS (SELECT 1 FROM sessions WHERE thread_id = $1 AND state IN `+liveStates+`)`, threadID).Scan(&live); err != nil {
		return err
	}
	if live {
		return ErrSessionLive
	}
	return nil
}
