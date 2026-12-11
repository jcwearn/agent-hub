package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Events about resuming a thread after a usage limit.
const (
	EventResumeScheduled = "resume_scheduled"
	EventResumeCancelled = "resume_cancelled"
	EventResumeGaveUp    = "resume_gave_up"
)

// ResumePlan is a scheduled resume, as its event carries it.
type ResumePlan struct {
	At      time.Time `json:"at"`
	Attempt int       `json:"attempt"`
	// Known is whether At is the reset time the API gave, rather than a guess.
	Known bool `json:"known"`
}

// ScheduleResume records the thread's next limit in a row. at picks the
// time from the attempt number (1 for the first limit). An attempt past
// maxAttempts gives up instead: the event is resume_gave_up and nothing is
// scheduled.
func (s *Store) ScheduleResume(ctx context.Context, threadID int64, maxAttempts int,
	at func(attempt int) (time.Time, bool)) (Event, error) {
	var e Event
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var attempt int
		err := tx.QueryRow(ctx,
			`UPDATE threads SET resume_attempt = resume_attempt + 1 WHERE id = $1 AND deleted_at IS NULL RETURNING resume_attempt`,
			threadID).Scan(&attempt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if attempt > maxAttempts {
			if _, err := tx.Exec(ctx, `UPDATE threads SET resume_at = NULL, resume_attempt = 0 WHERE id = $1`, threadID); err != nil {
				return err
			}
			e, err = appendStoreEvent(ctx, tx, threadID, EventResumeGaveUp, map[string]int{"attempts": attempt - 1})
			return err
		}
		when, known := at(attempt)
		if _, err := tx.Exec(ctx, `UPDATE threads SET resume_at = $2 WHERE id = $1`, threadID, when); err != nil {
			return err
		}
		e, err = appendStoreEvent(ctx, tx, threadID, EventResumeScheduled, ResumePlan{At: when.UTC(), Attempt: attempt, Known: known})
		return err
	})
	return e, err
}

// RescheduleResume moves a thread's resume to at without counting an
// attempt, as when no session could start. It returns ErrNotFound for a
// thread with no resume pending or claimed.
func (s *Store) RescheduleResume(ctx context.Context, threadID int64, at time.Time) (Event, error) {
	var e Event
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var attempt int
		err := tx.QueryRow(ctx,
			`UPDATE threads SET resume_at = $2 WHERE id = $1 AND resume_attempt > 0 AND deleted_at IS NULL RETURNING resume_attempt`,
			threadID, at).Scan(&attempt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		e, err = appendStoreEvent(ctx, tx, threadID, EventResumeScheduled, ResumePlan{At: at.UTC(), Attempt: attempt})
		return err
	})
	return e, err
}

// ClaimResume takes the thread's pending resume, due or not, so only one
// caller runs it. It returns ErrNotFound when none is pending.
func (s *Store) ClaimResume(ctx context.Context, threadID int64) error {
	var id int64
	err := s.pool.QueryRow(ctx,
		`UPDATE threads SET resume_at = NULL WHERE id = $1 AND resume_at IS NOT NULL AND deleted_at IS NULL RETURNING id`, threadID).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// DueResumes lists the threads whose resume time has come.
func (s *Store) DueResumes(ctx context.Context, now time.Time) ([]int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT id FROM threads WHERE resume_at <= $1 AND deleted_at IS NULL ORDER BY resume_at, id`, now)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[int64])
}

// CancelResume drops the thread's pending resume and its attempt count. It
// returns the resume_cancelled event, or nil when nothing was pending.
func (s *Store) CancelResume(ctx context.Context, threadID int64) (*Event, error) {
	var e *Event
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var pending bool
		err := tx.QueryRow(ctx, `
			UPDATE threads t SET resume_at = NULL, resume_attempt = 0
			FROM (SELECT id, resume_at IS NOT NULL AS pending FROM threads WHERE id = $1 FOR UPDATE) old
			WHERE t.id = old.id RETURNING old.pending`, threadID).Scan(&pending)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil || !pending {
			return err
		}
		ev, err := appendStoreEvent(ctx, tx, threadID, EventResumeCancelled, map[string]any{})
		e = &ev
		return err
	})
	return e, err
}

// ResetResumeAttempts starts the count of limits in a row again, after a
// turn that completed.
func (s *Store) ResetResumeAttempts(ctx context.Context, threadID int64) error {
	_, err := s.pool.Exec(ctx, `UPDATE threads SET resume_attempt = 0 WHERE id = $1 AND resume_attempt > 0 AND resume_at IS NULL`, threadID)
	return err
}
