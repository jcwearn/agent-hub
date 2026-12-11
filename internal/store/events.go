package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Event is one entry in a thread's transcript, numbered per thread. SSE
// clients send back the last Seq they saw as Last-Event-ID.
type Event struct {
	ThreadID  int64           `json:"threadId"`
	Seq       int64           `json:"seq"`
	TurnID    *int64          `json:"turnId,omitempty"`
	Kind      string          `json:"kind"`
	Payload   json.RawMessage `json:"payload"`
	CreatedAt time.Time       `json:"createdAt"`
}

const eventColumns = `thread_id, seq, turn_id, kind, payload, created_at`

func scanEvent(row pgx.Row) (Event, error) {
	var e Event
	err := row.Scan(&e.ThreadID, &e.Seq, &e.TurnID, &e.Kind, &e.Payload, &e.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, err
}

// querier is what appendEvent needs: the pool, or a transaction that also
// changes what the event records.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// AppendEvent adds an event to a thread's transcript under the next sequence
// number. turnID may be nil for events outside a turn.
func (s *Store) AppendEvent(ctx context.Context, threadID int64, turnID *int64, kind string, payload json.RawMessage) (Event, error) {
	var e Event
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		e, err = appendEvent(ctx, tx, threadID, turnID, kind, payload)
		return err
	})
	return e, err
}

// appendEvent takes the thread's next sequence number and records the event.
// Bumping last_seq locks the thread's row until the transaction ends, so
// concurrent appends to one thread commit in sequence order and a reader never
// sees seq n+1 before n. It also moves the thread up the list.
func appendEvent(ctx context.Context, q querier, threadID int64, turnID *int64, kind string, payload json.RawMessage) (Event, error) {
	if !json.Valid(payload) {
		return Event{}, fmt.Errorf("event %q: payload is not valid JSON", kind)
	}
	var seq int64
	err := q.QueryRow(ctx,
		`UPDATE threads SET last_seq = last_seq + 1, updated_at = now() WHERE id = $1 AND deleted_at IS NULL RETURNING last_seq`,
		threadID).Scan(&seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, err
	}
	return scanEvent(q.QueryRow(ctx,
		`INSERT INTO events (thread_id, seq, turn_id, kind, payload) VALUES ($1, $2, $3, $4, $5) RETURNING `+eventColumns,
		threadID, seq, turnID, kind, payload))
}

// EventsAfter returns up to limit of a thread's events with seq greater than
// after, oldest first.
func (s *Store) EventsAfter(ctx context.Context, threadID, after int64, limit int) ([]Event, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+eventColumns+` FROM events WHERE thread_id = $1 AND seq > $2 ORDER BY seq LIMIT $3`,
		threadID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	return events, rows.Err()
}
