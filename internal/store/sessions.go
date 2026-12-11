package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrSessionLive is returned when a thread already has a live session.
var ErrSessionLive = errors.New("thread already has a live session")

// ErrSessionEnded is returned when changing a session that has stopped or
// crashed.
var ErrSessionEnded = errors.New("session has ended")

// Session states. Starting, running, idle and stopping are live: the session
// has a pod and a valid token. Stopped and crashed are final.
const (
	SessionStarting = "starting"
	SessionRunning  = "running"
	SessionIdle     = "idle"
	SessionStopping = "stopping"
	SessionStopped  = "stopped"
	SessionCrashed  = "crashed"
)

// liveStates is the SQL list of live states.
const liveStates = `('starting', 'running', 'idle', 'stopping')`

// Session is one session pod's lifetime. The token hash stays in the
// database: nothing outside the store needs it back.
type Session struct {
	ID            int64      `json:"id"`
	ThreadID      int64      `json:"threadId"`
	Pod           string     `json:"pod"`
	State         string     `json:"state"`
	StartedAt     time.Time  `json:"startedAt"`
	LastActive    time.Time  `json:"lastActive"`
	StoppedAt     *time.Time `json:"stoppedAt,omitempty"`
	StoppedReason string     `json:"stoppedReason,omitempty"`
	// HostAcked is the last agent-host frame seq applied (see AckHostFrame).
	HostAcked int64 `json:"-"`
}

// Live reports whether the session still has a pod and a valid token.
func (s Session) Live() bool {
	return s.State != SessionStopped && s.State != SessionCrashed
}

const sessionColumns = `id, thread_id, pod, state, started_at, last_active, stopped_at, coalesce(stopped_reason, ''), host_acked`

func scanSession(row pgx.Row) (Session, error) {
	var s Session
	err := row.Scan(&s.ID, &s.ThreadID, &s.Pod, &s.State, &s.StartedAt, &s.LastActive, &s.StoppedAt, &s.StoppedReason, &s.HostAcked)
	if errors.Is(err, pgx.ErrNoRows) {
		return s, ErrNotFound
	}
	return s, err
}

func collectSessions(rows pgx.Rows, err error) ([]Session, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	sessions := []Session{}
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, s)
	}
	return sessions, rows.Err()
}

// CreateSession records a starting session for a thread, holding the sha256
// of its bearer token. It fails with ErrSessionLive if the thread already has
// a live session, and ErrNotFound if the thread does not exist or is
// deleted. Every session start comes through here, so this is where a deleted
// thread is kept from starting one: FOR KEY SHARE waits for a delete that is
// committing, then reads deleted_at again.
func (s *Store) CreateSession(ctx context.Context, threadID int64, pod string, tokenHash []byte) (Session, error) {
	if len(tokenHash) != 32 {
		return Session{}, fmt.Errorf("token hash is %d bytes, want a 32-byte sha256", len(tokenHash))
	}
	sess, err := scanSession(s.pool.QueryRow(ctx,
		`INSERT INTO sessions (thread_id, pod, token_hash)
		SELECT id, $2, $3 FROM threads WHERE id = $1 AND deleted_at IS NULL FOR KEY SHARE
		RETURNING `+sessionColumns,
		threadID, pod, tokenHash))
	if pgCode(err) == pgUniqueViolation {
		return Session{}, ErrSessionLive
	}
	return sess, err
}

// Session returns one session, live or not.
func (s *Store) Session(ctx context.Context, id int64) (Session, error) {
	return scanSession(s.pool.QueryRow(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = $1`, id))
}

// LiveSession returns the thread's live session, or ErrNotFound.
func (s *Store) LiveSession(ctx context.Context, threadID int64) (Session, error) {
	return scanSession(s.pool.QueryRow(ctx,
		`SELECT `+sessionColumns+` FROM sessions WHERE thread_id = $1 AND state IN `+liveStates, threadID))
}

// LiveSessions lists every live session, least recently active first: the
// order eviction considers them in.
func (s *Store) LiveSessions(ctx context.Context) ([]Session, error) {
	return collectSessions(s.pool.Query(ctx,
		`SELECT `+sessionColumns+` FROM sessions WHERE state IN `+liveStates+` ORDER BY last_active, id`))
}

// SessionByTokenHash returns the live session a bearer token belongs to. An
// ended session's token matches nothing.
func (s *Store) SessionByTokenHash(ctx context.Context, hash []byte) (Session, error) {
	return scanSession(s.pool.QueryRow(ctx,
		`SELECT `+sessionColumns+` FROM sessions WHERE token_hash = $1 AND state IN `+liveStates, hash))
}

// SetSessionState moves a live session to another live state and marks it
// active. Ending a session is EndSession's job.
func (s *Store) SetSessionState(ctx context.Context, id int64, state string) (Session, error) {
	switch state {
	case SessionStarting, SessionRunning, SessionIdle, SessionStopping:
	default:
		return Session{}, fmt.Errorf("SetSessionState: %q is not a live state", state)
	}
	return s.updateLiveSession(ctx, id, `state = $2, last_active = now()`, state)
}

// TouchSession marks a live session active now.
func (s *Store) TouchSession(ctx context.Context, id int64) (Session, error) {
	return s.updateLiveSession(ctx, id, `last_active = now()`)
}

// EndSession records that a session stopped or crashed, and revokes its
// token.
func (s *Store) EndSession(ctx context.Context, id int64, state, reason string) (Session, error) {
	if state != SessionStopped && state != SessionCrashed {
		return Session{}, fmt.Errorf("EndSession: %q is not a final state", state)
	}
	return s.updateLiveSession(ctx, id,
		`state = $2, stopped_reason = nullif($3, ''), stopped_at = now(), token_hash = NULL`, state, reason)
}

// updateLiveSession applies set to session id if it is live: ErrNotFound if
// there is no such session, ErrSessionEnded if it has ended. id is $1.
func (s *Store) updateLiveSession(ctx context.Context, id int64, set string, args ...any) (Session, error) {
	sess, err := scanSession(s.pool.QueryRow(ctx,
		`UPDATE sessions SET `+set+` WHERE id = $1 AND state IN `+liveStates+` RETURNING `+sessionColumns,
		append([]any{id}, args...)...))
	if errors.Is(err, ErrNotFound) {
		if _, err := s.Session(ctx, id); err != nil {
			return Session{}, err
		}
		return Session{}, ErrSessionEnded
	}
	return sess, err
}

// AckHostFrame records that agent-host frame seq of a live session has been
// applied. It reports false, changing nothing, if seq was applied already or
// the session has ended.
func (s *Store) AckHostFrame(ctx context.Context, sessionID, seq int64) (bool, error) {
	return ackHostFrame(ctx, s.pool, sessionID, seq)
}

func ackHostFrame(ctx context.Context, q querier, sessionID, seq int64) (bool, error) {
	err := q.QueryRow(ctx, `UPDATE sessions SET host_acked = $2
		WHERE id = $1 AND host_acked < $2 AND state IN `+liveStates+` RETURNING 1`, sessionID, seq).Scan(new(int))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// AppendHostEvent records an event that agent-host frame seq of a live session
// carries, and acks the frame, in one transaction: a frame resent after a
// reconnect or a controller restart is recorded once. It returns nil, with no
// error, if the frame was applied already or the session has ended.
func (s *Store) AppendHostEvent(ctx context.Context, sessionID, seq int64, turnID *int64, kind string, payload json.RawMessage) (*Event, error) {
	var ev *Event
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var threadID int64
		err := tx.QueryRow(ctx, `UPDATE sessions SET host_acked = $2
			WHERE id = $1 AND host_acked < $2 AND state IN `+liveStates+` RETURNING thread_id`, sessionID, seq).Scan(&threadID)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		e, err := appendEvent(ctx, tx, threadID, turnID, kind, payload)
		ev = &e
		return err
	})
	return ev, err
}

// StalledSession is a running session that has stored nothing for a while.
type StalledSession struct {
	ID int64
	// CardOpen is set when the last thing it stored is a permission card
	// still waiting for an answer.
	CardOpen bool
}

// StalledSessions returns the running sessions that have stored no SDK
// message or permission card for olderThan, counting from when each started.
// Real work stores progress (a running tool reports every 30s), so a session
// this quiet is waiting on a card nobody answered, or its host is stuck.
// Events before a session started are not its own: an earlier session's
// unanswered card does not count against a new one.
func (s *Store) StalledSessions(ctx context.Context, olderThan time.Duration) ([]StalledSession, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT s.id, coalesce(last.kind = 'permission_request' AND NOT EXISTS (
			SELECT 1 FROM events d WHERE d.thread_id = s.thread_id AND d.kind = 'permission_decision'
			AND d.payload->>'id' = last.payload->>'id'), false)
		FROM sessions s
		LEFT JOIN LATERAL (
			SELECT e.kind, e.payload, e.created_at FROM events e
			WHERE e.thread_id = s.thread_id AND e.kind IN ('sdk', 'permission_request') AND e.created_at >= s.started_at
			ORDER BY e.seq DESC LIMIT 1
		) last ON true
		WHERE s.state = 'running' AND greatest(s.started_at, last.created_at) < now() - make_interval(secs => $1)
		ORDER BY s.id`, olderThan.Seconds())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[StalledSession])
}
