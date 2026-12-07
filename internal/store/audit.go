package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuditEvent is one entry in the append-only audit log. ThreadID is nil for
// actions on no particular thread.
type AuditEvent struct {
	ID       int64           `json:"id"`
	At       time.Time       `json:"at"`
	Actor    string          `json:"actor"`
	ThreadID *int64          `json:"threadId,omitempty"`
	Kind     string          `json:"kind"`
	Target   string          `json:"target,omitempty"`
	Decision string          `json:"decision,omitempty"`
	Payload  json.RawMessage `json:"payload"`
}

// Audit appends e to the audit log and returns it as recorded. ID and At are
// assigned by the database; a nil Payload is stored as {}.
func (s *Store) Audit(ctx context.Context, e AuditEvent) (AuditEvent, error) {
	if e.Actor == "" || e.Kind == "" {
		return AuditEvent{}, errors.New("audit: actor and kind are required")
	}
	if len(e.Payload) == 0 {
		e.Payload = json.RawMessage(`{}`)
	} else if !json.Valid(e.Payload) {
		return AuditEvent{}, errors.New("audit: payload is not valid JSON")
	}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO audit_events (actor, thread_id, kind, target, decision, payload)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, at`,
		e.Actor, e.ThreadID, e.Kind, e.Target, e.Decision, e.Payload).Scan(&e.ID, &e.At)
	return e, err
}

// AuditForThread returns a thread's audit events, oldest first.
func (s *Store) AuditForThread(ctx context.Context, threadID int64) ([]AuditEvent, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, at, actor, thread_id, kind, target, decision, payload
		FROM audit_events WHERE thread_id = $1 ORDER BY id`, threadID)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (AuditEvent, error) {
		var e AuditEvent
		err := row.Scan(&e.ID, &e.At, &e.Actor, &e.ThreadID, &e.Kind, &e.Target, &e.Decision, &e.Payload)
		return e, err
	})
}
