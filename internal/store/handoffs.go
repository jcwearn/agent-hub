package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrHandoffAnswered is returned when a handoff card already has its answer.
var ErrHandoffAnswered = errors.New("this card has already been answered")

// EventHandoffAnswered records a handoff card's answer, alongside the message
// carrying it.
const EventHandoffAnswered = "handoff_answered"

// Handoff answers.
const (
	HandoffDone     = "done"
	HandoffOutput   = "output"
	HandoffDeclined = "declined"
)

// Handoff kinds: a step for the user, or a pull request to merge.
const (
	HandoffAction = "action"
	HandoffMerge  = "merge"
)

// ValidHandoffResponse reports whether r is a handoff answer.
func ValidHandoffResponse(r string) bool {
	return r == HandoffDone || r == HandoffOutput || r == HandoffDeclined
}

// Handoff is a step the agent asked the user to take.
type Handoff struct {
	ID        int64  `json:"id"`
	ThreadID  int64  `json:"threadId"`
	RequestID string `json:"requestId"`
	Kind      string `json:"kind"`
	// Repo is a merge card's repo, owner/name.
	Repo         string    `json:"repo,omitempty"`
	Title        string    `json:"title"`
	Why          string    `json:"why"`
	Branch       string    `json:"branch,omitempty"`
	Commands     []string  `json:"commands"`
	Expected     string    `json:"expected"`
	Status       string    `json:"status"`
	Response     string    `json:"response,omitempty"`
	ResponseText string    `json:"responseText,omitempty"`
	MessageID    *int64    `json:"messageId,omitempty"`
	DecidedBy    string    `json:"decidedBy,omitempty"`
	CreatedAt    time.Time `json:"createdAt"`
}

const handoffColumns = `id, thread_id, request_id, kind, repo, title, why, branch, commands, expected, status,
	coalesce(response, ''), response_text, message_id, coalesce(decided_by, ''), created_at`

func scanHandoff(row pgx.Row) (Handoff, error) {
	var h Handoff
	var commands []byte
	err := row.Scan(&h.ID, &h.ThreadID, &h.RequestID, &h.Kind, &h.Repo, &h.Title, &h.Why, &h.Branch, &commands, &h.Expected, &h.Status,
		&h.Response, &h.ResponseText, &h.MessageID, &h.DecidedBy, &h.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return h, ErrNotFound
	}
	if err != nil {
		return h, err
	}
	return h, json.Unmarshal(commands, &h.Commands)
}

// RaiseHandoff records a handoff card as pending. Raising the same card
// again changes nothing.
func (s *Store) RaiseHandoff(ctx context.Context, h Handoff) error {
	if h.Commands == nil {
		h.Commands = []string{}
	}
	if h.Kind == "" {
		h.Kind = HandoffAction
	}
	commands, err := json.Marshal(h.Commands)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO handoffs (thread_id, request_id, kind, repo, title, why, branch, commands, expected)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT (request_id) DO NOTHING`,
		h.ThreadID, h.RequestID, h.Kind, h.Repo, h.Title, h.Why, h.Branch, commands, h.Expected)
	if pgCode(err) == pgForeignKeyViolation {
		return ErrNotFound
	}
	return err
}

// Handoff returns a thread's handoff card.
func (s *Store) Handoff(ctx context.Context, threadID int64, requestID string) (Handoff, error) {
	return scanHandoff(s.pool.QueryRow(ctx,
		`SELECT `+handoffColumns+` FROM handoffs WHERE thread_id = $1 AND request_id = $2`, threadID, requestID))
}

// AnswerHandoff records the user's answer to a pending handoff card and, in
// the same transaction, queues compose(answered card) as a message to the
// agent. It returns the card, the message, and the events appended, in seq
// order: the message's, then the answer's.
func (s *Store) AnswerHandoff(ctx context.Context, threadID int64, requestID, response, text, by string,
	compose func(Handoff) string) (Handoff, Message, []Event, error) {
	if !ValidHandoffResponse(response) {
		return Handoff{}, Message{}, nil, errors.New("handoff: unknown response")
	}
	status := HandoffDone
	if response == HandoffDeclined {
		status = HandoffDeclined
	}
	var (
		h      Handoff
		msg    Message
		events []Event
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		h, err = scanHandoff(tx.QueryRow(ctx, `
			UPDATE handoffs SET status = $3, response = $4, response_text = $5, decided_by = $6, decided_at = now()
			WHERE thread_id = $1 AND request_id = $2 AND status = 'pending'
			RETURNING `+handoffColumns, threadID, requestID, status, response, text, by))
		if errors.Is(err, ErrNotFound) {
			var answered bool
			if tx.QueryRow(ctx, `SELECT true FROM handoffs WHERE thread_id = $1 AND request_id = $2`,
				threadID, requestID).Scan(&answered) == nil {
				return ErrHandoffAnswered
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
		var ev *Event
		msg, ev, err = insertMessage(ctx, tx, threadID, clientID, compose(h), by, nil)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE handoffs SET message_id = $1 WHERE id = $2`, msg.ID, h.ID); err != nil {
			return err
		}
		h.MessageID = &msg.ID
		answered, err := appendStoreEvent(ctx, tx, threadID, EventHandoffAnswered, map[string]any{
			"id": h.RequestID, "response": response, "text": text, "by": by, "messageId": msg.ID,
		})
		if err != nil {
			return err
		}
		events = []Event{*ev, answered}
		return nil
	})
	if err != nil {
		return Handoff{}, Message{}, nil, err
	}
	return h, msg, events, nil
}
