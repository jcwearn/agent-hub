package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// Attachment limits the schema and the API share.
const (
	MaxAttachmentSize     = 10 << 20
	MaxMessageAttachments = 5
	MaxAttachmentName     = 200
)

// ErrInvalidAttachments is returned for a message with too many attachments,
// or one that names an upload the thread does not have unclaimed.
var ErrInvalidAttachments = errors.New("attachments must be at most 5 of this thread's unsent uploads")

// Attachment is a file sent with a message. Data is loaded only when the
// file itself is read.
type Attachment struct {
	ID        int64     `json:"id"`
	ThreadID  int64     `json:"-"`
	MessageID *int64    `json:"-"`
	Name      string    `json:"name"`
	MediaType string    `json:"mediaType"`
	Size      int       `json:"size"`
	CreatedAt time.Time `json:"createdAt"`
	Data      []byte    `json:"-"`
}

const attachmentColumns = `id, thread_id, message_id, name, media_type, size, created_at`

type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func scanAttachments(rows pgx.Rows, err error) ([]Attachment, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Attachment{}
	for rows.Next() {
		var a Attachment
		if err := rows.Scan(&a.ID, &a.ThreadID, &a.MessageID, &a.Name, &a.MediaType, &a.Size, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// CreateAttachment stores an upload for the thread, not yet sent with any
// message.
func (s *Store) CreateAttachment(ctx context.Context, threadID int64, name, mediaType string, data []byte, createdBy string) (Attachment, error) {
	a := Attachment{ThreadID: threadID, Name: name, MediaType: mediaType, Size: len(data)}
	err := s.pool.QueryRow(ctx, `
		INSERT INTO attachments (thread_id, name, media_type, size, data, created_by)
		VALUES ($1, $2, $3, $4, $5, $6) RETURNING id, created_at`,
		threadID, name, mediaType, len(data), data, createdBy).Scan(&a.ID, &a.CreatedAt)
	if pgCode(err) == pgForeignKeyViolation {
		return Attachment{}, ErrNotFound
	}
	return a, err
}

// Attachment returns one of the thread's attachments with its data, or
// ErrNotFound when the thread has no attachment with that id.
func (s *Store) Attachment(ctx context.Context, threadID, id int64) (Attachment, error) {
	var a Attachment
	err := s.pool.QueryRow(ctx, `SELECT `+attachmentColumns+`, data FROM attachments WHERE id = $1 AND thread_id = $2`,
		id, threadID).Scan(&a.ID, &a.ThreadID, &a.MessageID, &a.Name, &a.MediaType, &a.Size, &a.CreatedAt, &a.Data)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNotFound
	}
	return a, err
}

// messageAttachments lists a message's attachments, in upload order.
func messageAttachments(ctx context.Context, q rowsQuerier, messageID int64) ([]Attachment, error) {
	return scanAttachments(q.Query(ctx,
		`SELECT `+attachmentColumns+` FROM attachments WHERE message_id = $1 ORDER BY id`, messageID))
}

// claimAttachments gives the thread's unclaimed uploads ids to the message,
// all or none: an id that is another thread's, already sent or repeated is
// ErrInvalidAttachments.
func claimAttachments(ctx context.Context, tx pgx.Tx, threadID, messageID int64, ids []int64) ([]Attachment, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	got, err := scanAttachments(tx.Query(ctx, `
		UPDATE attachments SET message_id = $1
		WHERE thread_id = $2 AND message_id IS NULL AND id = ANY($3)
		RETURNING `+attachmentColumns, messageID, threadID, ids))
	if err != nil {
		return nil, err
	}
	if len(got) != len(ids) {
		return nil, ErrInvalidAttachments
	}
	return messageAttachments(ctx, tx, messageID)
}
