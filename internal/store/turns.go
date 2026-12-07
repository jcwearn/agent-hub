package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrTurnRunning is returned when a thread already has a running turn.
var ErrTurnRunning = errors.New("thread already has a running turn")

// ErrTurnEnded is returned when ending a turn that has already ended.
var ErrTurnEnded = errors.New("turn has ended")

// Who started a turn: the user, or the agent on its own (for example when a
// background task finishes).
const (
	StartedByUser  = "user"
	StartedByAgent = "agent"
)

// Event kinds recording a turn starting and ending, appended with the change.
const (
	EventTurnStarted = "turn_started"
	EventTurnEnded   = "turn_ended"
)

// Turn statuses.
const (
	TurnRunning     = "running"
	TurnCompleted   = "completed"
	TurnInterrupted = "interrupted"
	TurnFailed      = "failed"
)

// Turn is one run of the agent, from a prompt (or the agent waking itself) to
// its result.
type Turn struct {
	ID            int64           `json:"id"`
	ThreadID      int64           `json:"threadId"`
	SessionID     int64           `json:"sessionId"`
	StartedBy     string          `json:"startedBy"`
	Status        string          `json:"status"`
	Usage         json.RawMessage `json:"usage,omitempty"`
	FailureReason string          `json:"failureReason,omitempty"`
	StartedAt     time.Time       `json:"startedAt"`
	EndedAt       *time.Time      `json:"endedAt,omitempty"`
}

const turnColumns = `id, thread_id, session_id, started_by, status, usage, coalesce(failure_reason, ''), started_at, ended_at`

func scanTurn(row pgx.Row) (Turn, error) {
	var t Turn
	err := row.Scan(&t.ID, &t.ThreadID, &t.SessionID, &t.StartedBy, &t.Status, &t.Usage, &t.FailureReason, &t.StartedAt, &t.EndedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// StartTurn records a running turn in a live session, and appends a
// turn_started event, in one transaction. It fails with ErrTurnRunning if the
// thread already has one, and ErrNotFound if the session does not exist or has
// ended.
func (s *Store) StartTurn(ctx context.Context, sessionID int64, startedBy string) (Turn, Event, error) {
	if startedBy != StartedByUser && startedBy != StartedByAgent {
		return Turn{}, Event{}, fmt.Errorf("StartTurn: unknown starter %q", startedBy)
	}
	var (
		t  Turn
		ev Event
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		t, err = scanTurn(tx.QueryRow(ctx, `
			INSERT INTO turns (thread_id, session_id, started_by)
			SELECT thread_id, id, $2 FROM sessions WHERE id = $1 AND state IN `+liveStates+`
			RETURNING `+turnColumns, sessionID, startedBy))
		if err != nil {
			return err
		}
		ev, err = appendTurnEvent(ctx, tx, t, EventTurnStarted)
		return err
	})
	if pgCode(err) == pgUniqueViolation {
		return Turn{}, Event{}, ErrTurnRunning
	}
	if err != nil {
		return Turn{}, Event{}, err
	}
	return t, ev, nil
}

// RunningTurn returns the thread's running turn, or ErrNotFound.
func (s *Store) RunningTurn(ctx context.Context, threadID int64) (Turn, error) {
	return scanTurn(s.pool.QueryRow(ctx,
		`SELECT `+turnColumns+` FROM turns WHERE thread_id = $1 AND status = 'running'`, threadID))
}

// EndTurn records how a running turn ended, and appends a turn_ended event, in
// one transaction. usage may be nil (a turn that failed before its result),
// and reason is kept only for failures.
func (s *Store) EndTurn(ctx context.Context, id int64, status string, usage json.RawMessage, reason string) (Turn, Event, error) {
	switch status {
	case TurnCompleted, TurnInterrupted, TurnFailed:
	default:
		return Turn{}, Event{}, fmt.Errorf("EndTurn: %q is not a final status", status)
	}
	if status != TurnFailed {
		reason = ""
	}
	if len(usage) == 0 {
		usage = nil
	} else if !json.Valid(usage) {
		return Turn{}, Event{}, errors.New("EndTurn: usage is not valid JSON")
	}
	var (
		t  Turn
		ev Event
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		t, err = scanTurn(tx.QueryRow(ctx, `
			UPDATE turns SET status = $2, usage = $3, failure_reason = nullif($4, ''), ended_at = now()
			WHERE id = $1 AND status = 'running' RETURNING `+turnColumns, id, status, usage, reason))
		if errors.Is(err, ErrNotFound) {
			if err := tx.QueryRow(ctx, `SELECT 1 FROM turns WHERE id = $1`, id).Scan(new(int)); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrNotFound
				}
				return err
			}
			return ErrTurnEnded
		}
		if err != nil {
			return err
		}
		ev, err = appendTurnEvent(ctx, tx, t, EventTurnEnded)
		return err
	})
	if err != nil {
		return Turn{}, Event{}, err
	}
	return t, ev, nil
}

// appendTurnEvent records a turn starting or ending, as part of the turn.
func appendTurnEvent(ctx context.Context, q querier, t Turn, kind string) (Event, error) {
	raw, err := json.Marshal(t)
	if err != nil {
		return Event{}, err
	}
	return appendEvent(ctx, q, t.ThreadID, &t.ID, kind, raw)
}
