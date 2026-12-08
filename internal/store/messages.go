package store

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// ErrInvalidMessage is returned for a message that is too long, or blank
// with nothing attached.
var ErrInvalidMessage = errors.New("message must be 1 to 100000 characters, or attach a file")

// ErrInvalidClientID is returned when a message's client id is not a UUID.
var ErrInvalidClientID = errors.New("client id must be a UUID")

// MaxMessageLen is the longest message, in characters, the schema accepts.
const MaxMessageLen = 100000

// Message states: queued until agent-host hands the message to the SDK.
const (
	MessageQueued    = "queued"
	MessageDelivered = "delivered"
	MessageFailed    = "failed"
)

// Event kinds the store writes itself, alongside the change they record.
const (
	EventUserMessage      = "user_message"
	EventMessageDelivered = "message_delivered"
	EventMessageFailed    = "message_failed"
)

// pgInvalidText is the SQLSTATE for input a type cannot parse, here a
// malformed UUID.
const pgInvalidText = "22P02"

// Message is what the user typed into a thread.
type Message struct {
	ID          int64      `json:"id"`
	ThreadID    int64      `json:"threadId"`
	ClientID    string     `json:"clientId"`
	Text        string     `json:"text"`
	State       string     `json:"state"`
	CreatedBy   string     `json:"createdBy"`
	CreatedAt   time.Time  `json:"createdAt"`
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
	// Attachments are the files sent with it, in upload order.
	Attachments []Attachment `json:"attachments,omitempty"`
}

const messageColumns = `id, thread_id, client_id::text, text, state, created_by, created_at, delivered_at`

func scanMessage(row pgx.Row) (Message, error) {
	var m Message
	err := row.Scan(&m.ID, &m.ThreadID, &m.ClientID, &m.Text, &m.State, &m.CreatedBy, &m.CreatedAt, &m.DeliveredAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return m, ErrNotFound
	}
	return m, err
}

// CreateMessage queues a message and records it in the transcript in one
// transaction, claiming the attachments (ids of the thread's unclaimed
// uploads) for it. clientID makes it idempotent: a retry with the same id
// returns the first message and a nil event, and appends nothing.
func (s *Store) CreateMessage(ctx context.Context, threadID int64, clientID, text, createdBy string, attachments []int64) (Message, *Event, error) {
	if utf8.RuneCountInString(text) > MaxMessageLen || (strings.TrimSpace(text) == "" && len(attachments) == 0) {
		return Message{}, nil, ErrInvalidMessage
	}
	if len(attachments) > MaxMessageAttachments {
		return Message{}, nil, ErrInvalidAttachments
	}
	var (
		msg Message
		ev  *Event
	)
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		var err error
		msg, ev, err = insertMessage(ctx, tx, threadID, clientID, text, createdBy, attachments)
		return err
	})
	switch pgCode(err) {
	case pgForeignKeyViolation:
		return Message{}, nil, ErrNotFound
	case pgInvalidText:
		return Message{}, nil, ErrInvalidClientID
	}
	if err != nil {
		return Message{}, nil, err
	}
	return msg, ev, nil
}

// insertMessage queues a message, claims its attachments and appends its
// event in tx, or returns the message already queued with clientID and a nil
// event.
func insertMessage(ctx context.Context, tx pgx.Tx, threadID int64, clientID, text, createdBy string, attachments []int64) (Message, *Event, error) {
	msg, err := scanMessage(tx.QueryRow(ctx, `
		INSERT INTO messages (thread_id, client_id, text, created_by) VALUES ($1, $2, $3, $4)
		ON CONFLICT (thread_id, client_id) DO NOTHING RETURNING `+messageColumns,
		threadID, clientID, text, createdBy))
	if errors.Is(err, ErrNotFound) {
		msg, err = scanMessage(tx.QueryRow(ctx,
			`SELECT `+messageColumns+` FROM messages WHERE thread_id = $1 AND client_id = $2`, threadID, clientID))
		if err != nil {
			return msg, nil, err
		}
		// A retry: the first attempt claimed them.
		msg.Attachments, err = messageAttachments(ctx, tx, msg.ID)
		return msg, nil, err
	}
	if err != nil {
		return msg, nil, err
	}
	if msg.Attachments, err = claimAttachments(ctx, tx, threadID, msg.ID, attachments); err != nil {
		return msg, nil, err
	}
	e, err := appendStoreEvent(ctx, tx, threadID, EventUserMessage, msg)
	return msg, &e, err
}

// MarkMessageDelivered records that agent-host handed a queued message of the
// thread to the SDK. A message that is no longer queued is left alone and
// returns a nil event; one of another thread is ErrNotFound.
func (s *Store) MarkMessageDelivered(ctx context.Context, threadID, id int64) (*Event, error) {
	return s.settleMessage(ctx, threadID, id, `state = 'delivered', delivered_at = now()`, EventMessageDelivered,
		map[string]any{"id": id})
}

// MarkMessageFailed records that a queued message will never be delivered,
// for example because its session could not start.
func (s *Store) MarkMessageFailed(ctx context.Context, threadID, id int64, reason string) (*Event, error) {
	return s.settleMessage(ctx, threadID, id, `state = 'failed'`, EventMessageFailed,
		map[string]any{"id": id, "reason": reason})
}

// settleMessage moves a queued message out of the queue and appends kind to
// its thread's transcript, in one transaction.
func (s *Store) settleMessage(ctx context.Context, threadID, id int64, set, kind string, payload any) (*Event, error) {
	var ev *Event
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `UPDATE messages SET `+set+`
			WHERE id = $1 AND thread_id = $2 AND state = 'queued' RETURNING thread_id`, id, threadID).Scan(&threadID)
		if errors.Is(err, pgx.ErrNoRows) {
			if err := tx.QueryRow(ctx, `SELECT 1 FROM messages WHERE id = $1 AND thread_id = $2`, id, threadID).Scan(new(int)); errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			} else if err != nil {
				return err
			}
			return nil
		}
		if err != nil {
			return err
		}
		e, err := appendStoreEvent(ctx, tx, threadID, kind, payload)
		ev = &e
		return err
	})
	if err != nil {
		return nil, err
	}
	return ev, nil
}

// QueuedMessages lists a thread's undelivered messages, oldest first: what a
// new session must be sent.
func (s *Store) QueuedMessages(ctx context.Context, threadID int64) ([]Message, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT `+messageColumns+` FROM messages WHERE thread_id = $1 AND state = 'queued' ORDER BY id`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	msgs := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i := range msgs {
		if msgs[i].Attachments, err = messageAttachments(ctx, s.pool, msgs[i].ID); err != nil {
			return nil, err
		}
	}
	return msgs, nil
}

// appendStoreEvent appends an event outside any turn whose payload the store
// builds itself.
func appendStoreEvent(ctx context.Context, q querier, threadID int64, kind string, payload any) (Event, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return Event{}, err
	}
	return appendEvent(ctx, q, threadID, nil, kind, raw)
}
