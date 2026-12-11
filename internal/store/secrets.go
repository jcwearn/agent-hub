package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	// ErrSecretOpen is returned when the file already has an open card.
	ErrSecretOpen = errors.New("this file already has a secret card waiting for the user")
	// ErrSecretLimit is returned when the thread has MaxOpenSecrets open
	// cards.
	ErrSecretLimit = errors.New("this thread already has the most secret cards open at once")
	// ErrSecretState is returned when a card is not in a state the answer
	// applies to.
	ErrSecretState = errors.New("this card is not waiting for that answer")
)

// MaxOpenSecrets is how many secret cards a thread may have open at once.
const MaxOpenSecrets = 3

// Secret card events.
const (
	EventSecretRequest  = "secret_request"
	EventSecretDecision = "secret_decision"
	// EventSecretSynced is the merge watch telling the agent its PR merged.
	EventSecretSynced = "secret_synced"
)

// Secret card states.
const (
	SecretNeedsApproval = "needs_approval"
	SecretPending       = "pending"
	SecretCreated       = "created"
	SecretDeclined      = "declined"
	// SecretSyncedNotified is a created card whose PR merged, and whose
	// agent was told to confirm the ExternalSecret synced.
	SecretSyncedNotified = "synced_notified"
)

// Answers to a secret card. "created", the answer that the values exist,
// is SecretCreated.
const (
	SecretApprove = "approve"
	SecretDecline = "declined"
)

// SecretReasons are why a user may decline a card. There is no free text,
// so nothing the user types can carry a secret value.
var SecretReasons = map[string]string{
	"wrong_keys":  "the keys are not the right ones",
	"not_now":     "not now",
	"use_handoff": "raise a request_user_action handoff instead",
	"other":       "no reason given; ask the user in the thread if you need one",
}

// SecretKey is one Bitwarden name a card asks for.
type SecretKey struct {
	Name        string   `json:"name"`
	Store       string   `json:"store"`
	Class       string   `json:"class"`
	Reasons     []string `json:"reasons,omitempty"`
	Description string   `json:"description"`
	// Kind is entered (the user has the value) or random (the user
	// generates one).
	Kind string `json:"kind"`
}

// SecretRequest is a secret card: metadata only.
type SecretRequest struct {
	ID            int64       `json:"id"`
	ThreadID      int64       `json:"threadId"`
	RequestID     string      `json:"requestId"`
	Repo          string      `json:"repo"`
	Branch        string      `json:"branch"`
	Path          string      `json:"path"`
	Namespace     string      `json:"namespace"`
	Names         []string    `json:"names"`
	Commit        string      `json:"commit"`
	MergeBase     string      `json:"mergeBase"`
	MainCommit    string      `json:"mainCommit"`
	Digest        string      `json:"digest"`
	CheckedCommit string      `json:"checkedCommit,omitempty"`
	Keys          []SecretKey `json:"keys"`
	Status        string      `json:"status"`
	Reason        string      `json:"reason,omitempty"`
	MessageID     *int64      `json:"messageId,omitempty"`
	ApprovedBy    string      `json:"approvedBy,omitempty"`
	DecidedBy     string      `json:"decidedBy,omitempty"`
	// CreatedAt is when the card was raised. Left out of the JSON, so event
	// payloads are as before.
	CreatedAt time.Time `json:"-"`
}

const secretColumns = `id, thread_id, request_id, repo, branch, path, namespace, names, commit_sha, merge_base,
	main_commit, digest, checked_commit, keys, status, coalesce(reason, ''), message_id, coalesce(approved_by, ''),
	coalesce(decided_by, ''), created_at`

func scanSecret(row pgx.Row) (SecretRequest, error) {
	var r SecretRequest
	var names, keys []byte
	err := row.Scan(&r.ID, &r.ThreadID, &r.RequestID, &r.Repo, &r.Branch, &r.Path, &r.Namespace, &names, &r.Commit,
		&r.MergeBase, &r.MainCommit, &r.Digest, &r.CheckedCommit, &keys, &r.Status, &r.Reason, &r.MessageID,
		&r.ApprovedBy, &r.DecidedBy, &r.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return r, ErrNotFound
	}
	if err != nil {
		return r, err
	}
	if err := json.Unmarshal(names, &r.Names); err != nil {
		return r, err
	}
	return r, json.Unmarshal(keys, &r.Keys)
}

// RaiseSecretRequest records a card, as needs_approval or pending, and
// appends its event. A thread with MaxOpenSecrets open cards gets
// ErrSecretLimit; a file with an open card, ErrSecretOpen.
func (s *Store) RaiseSecretRequest(ctx context.Context, r SecretRequest) (SecretRequest, Event, error) {
	if r.Status != SecretNeedsApproval && r.Status != SecretPending {
		return SecretRequest{}, Event{}, errors.New("secret request: a new card is needs_approval or pending")
	}
	names, err := json.Marshal(r.Names)
	if err != nil {
		return SecretRequest{}, Event{}, err
	}
	keys, err := json.Marshal(r.Keys)
	if err != nil {
		return SecretRequest{}, Event{}, err
	}
	var (
		out SecretRequest
		ev  Event
	)
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		// Lock the thread, so two raises cannot both pass the limit.
		var one int
		if err := tx.QueryRow(ctx, `SELECT 1 FROM threads WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, r.ThreadID).Scan(&one); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		var open int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM secret_requests
			WHERE thread_id = $1 AND status IN ('needs_approval', 'pending')`, r.ThreadID).Scan(&open); err != nil {
			return err
		}
		if open >= MaxOpenSecrets {
			return ErrSecretLimit
		}
		var err error
		out, err = scanSecret(tx.QueryRow(ctx, `
			INSERT INTO secret_requests (thread_id, request_id, repo, branch, path, namespace, names, commit_sha,
				merge_base, main_commit, digest, keys, status)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING `+secretColumns,
			r.ThreadID, r.RequestID, r.Repo, r.Branch, r.Path, r.Namespace, names, r.Commit, r.MergeBase,
			r.MainCommit, r.Digest, keys, r.Status))
		if pgCode(err) == pgUniqueViolation {
			return ErrSecretOpen
		}
		if err != nil {
			return err
		}
		ev, err = appendStoreEvent(ctx, tx, r.ThreadID, EventSecretRequest, out)
		return err
	})
	if err != nil {
		return SecretRequest{}, Event{}, err
	}
	return out, ev, nil
}

// SecretRequest returns the thread's card requestID.
func (s *Store) SecretRequest(ctx context.Context, threadID int64, requestID string) (SecretRequest, error) {
	return scanSecret(s.pool.QueryRow(ctx, `SELECT `+secretColumns+` FROM secret_requests
		WHERE thread_id = $1 AND request_id = $2`, threadID, requestID))
}

// DecideSecretRequest records the user's answer to a card:
//   - approve moves needs_approval to pending, with no message;
//   - created moves pending to created;
//   - declined (with one of SecretReasons) moves either open state to
//     declined.
//
// checked is the commit the caller's re-check passed at ("" for declined).
// Created and declined queue compose(card) as a message to the agent in the
// same transaction. It returns the card, the message (nil for approve) and
// the events appended, in seq order. A card in another state gets
// ErrSecretState; an unknown one, or another thread's, ErrNotFound.
func (s *Store) DecideSecretRequest(ctx context.Context, threadID int64, requestID, response, reason, checked, by string,
	compose func(SecretRequest) string) (SecretRequest, *Message, []Event, error) {
	var set, from string
	args := []any{threadID, requestID, by}
	switch response {
	case SecretApprove:
		set, from = `status = 'pending', approved_by = $3, approved_at = now(), checked_commit = $4`, `'needs_approval'`
		args = append(args, checked)
	case SecretCreated:
		set, from = `status = 'created', decided_by = $3, decided_at = now(), checked_commit = $4`, `'pending'`
		args = append(args, checked)
	case SecretDecline:
		if _, ok := SecretReasons[reason]; !ok {
			return SecretRequest{}, nil, nil, errors.New("secret request: unknown decline reason")
		}
		set, from = `status = 'declined', reason = $4, decided_by = $3, decided_at = now()`, `'needs_approval', 'pending'`
		args = append(args, reason)
	default:
		return SecretRequest{}, nil, nil, errors.New("secret request: unknown response")
	}
	var (
		r      SecretRequest
		msg    *Message
		events []Event
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		r, err = scanSecret(tx.QueryRow(ctx, `UPDATE secret_requests SET `+set+`
			WHERE thread_id = $1 AND request_id = $2 AND status IN (`+from+`)
			RETURNING `+secretColumns, args...))
		if errors.Is(err, ErrNotFound) {
			var exists bool
			if tx.QueryRow(ctx, `SELECT true FROM secret_requests WHERE thread_id = $1 AND request_id = $2`,
				threadID, requestID).Scan(&exists) == nil {
				return ErrSecretState
			}
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		payload := map[string]any{"id": r.RequestID, "response": response, "status": r.Status, "by": by}
		if reason != "" {
			payload["reason"] = reason
		}
		if response != SecretApprove {
			var clientID string
			if err := tx.QueryRow(ctx, `SELECT gen_random_uuid()::text`).Scan(&clientID); err != nil {
				return err
			}
			m, ev, err := insertMessage(ctx, tx, threadID, clientID, compose(r), by, nil)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE secret_requests SET message_id = $1 WHERE id = $2`, m.ID, r.ID); err != nil {
				return err
			}
			r.MessageID, msg = &m.ID, &m
			payload["messageId"] = m.ID
			events = append(events, *ev)
		}
		decided, err := appendStoreEvent(ctx, tx, threadID, EventSecretDecision, payload)
		if err != nil {
			return err
		}
		events = append(events, decided)
		return nil
	})
	if err != nil {
		return SecretRequest{}, nil, nil, err
	}
	return r, msg, events, nil
}

// WatchedSecrets returns the created cards decided at or after since, newest
// first: the ones the merge watch looks for a merged PR for.
func (s *Store) WatchedSecrets(ctx context.Context, since time.Time) ([]SecretRequest, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+secretColumns+` FROM secret_requests
		WHERE status = 'created' AND decided_at >= $1
		AND thread_id IN (SELECT id FROM threads WHERE deleted_at IS NULL) ORDER BY id DESC`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecretRequest
	for rows.Next() {
		r, err := scanSecret(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NotifySecretSynced moves a created card to synced_notified, records the
// PR, queues text to the agent as by, and appends a secret_synced event, in
// one transaction: a card is notified once, however often it is asked. It
// returns the card, the message and the events appended, in seq order. A
// card in another state gets ErrSecretState; an unknown one, ErrNotFound.
func (s *Store) NotifySecretSynced(ctx context.Context, threadID int64, requestID string, pr int, changed bool,
	text, by string) (SecretRequest, Message, []Event, error) {
	var (
		r      SecretRequest
		msg    Message
		events []Event
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		r, err = scanSecret(tx.QueryRow(ctx, `UPDATE secret_requests SET status = 'synced_notified', pr_number = $3
			WHERE thread_id = $1 AND request_id = $2 AND status = 'created'
			RETURNING `+secretColumns, threadID, requestID, pr))
		if errors.Is(err, ErrNotFound) {
			var exists bool
			if tx.QueryRow(ctx, `SELECT true FROM secret_requests WHERE thread_id = $1 AND request_id = $2`,
				threadID, requestID).Scan(&exists) == nil {
				return ErrSecretState
			}
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var clientID string
		if err := tx.QueryRow(ctx, `SELECT gen_random_uuid()::text`).Scan(&clientID); err != nil {
			return err
		}
		m, ev, err := insertMessage(ctx, tx, threadID, clientID, text, by, nil)
		if err != nil {
			return err
		}
		msg = m
		events = append(events, *ev)
		synced, err := appendStoreEvent(ctx, tx, threadID, EventSecretSynced, map[string]any{
			"id": r.RequestID, "status": r.Status, "prNumber": pr, "messageId": m.ID, "changed": changed,
		})
		if err != nil {
			return err
		}
		events = append(events, synced)
		return nil
	})
	if err != nil {
		return SecretRequest{}, Message{}, nil, err
	}
	return r, msg, events, nil
}
