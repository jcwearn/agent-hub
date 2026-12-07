package store

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// ErrNotFound is returned when a thread does not exist.
var ErrNotFound = errors.New("not found")

// ErrInvalidTitle is returned for a title that is blank or too long.
var ErrInvalidTitle = errors.New("title must be 1 to 200 characters")

// MaxTitleLen is the longest title, in characters, the schema accepts.
const MaxTitleLen = 200

// DefaultTitle names a thread created without one.
const DefaultTitle = "New thread"

// Thread is one conversation.
type Thread struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

const threadColumns = `id, title, created_by, created_at, updated_at`

func scanThread(row pgx.Row) (Thread, error) {
	var t Thread
	err := row.Scan(&t.ID, &t.Title, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// normalizeTitle trims title and checks its length. An empty title is
// allowed only where fallback is non-empty.
func normalizeTitle(title, fallback string) (string, error) {
	title = strings.Join(strings.Fields(title), " ")
	if title == "" {
		title = fallback
	}
	if title == "" || utf8.RuneCountInString(title) > MaxTitleLen {
		return "", ErrInvalidTitle
	}
	return title, nil
}

// CreateThread records a new thread. A blank title becomes DefaultTitle.
func (s *Store) CreateThread(ctx context.Context, title, createdBy string) (Thread, error) {
	title, err := normalizeTitle(title, DefaultTitle)
	if err != nil {
		return Thread{}, err
	}
	return scanThread(s.pool.QueryRow(ctx,
		`INSERT INTO threads (title, created_by) VALUES ($1, $2) RETURNING `+threadColumns, title, createdBy))
}

// Thread returns one thread.
func (s *Store) Thread(ctx context.Context, id int64) (Thread, error) {
	return scanThread(s.pool.QueryRow(ctx, `SELECT `+threadColumns+` FROM threads WHERE id = $1`, id))
}

// Threads lists every thread, most recently updated first.
func (s *Store) Threads(ctx context.Context) ([]Thread, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+threadColumns+` FROM threads ORDER BY updated_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	threads := []Thread{}
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		threads = append(threads, t)
	}
	return threads, rows.Err()
}

// RenameThread sets a thread's title. Renaming does not move the thread up
// the list: updated_at tracks conversation, not housekeeping.
func (s *Store) RenameThread(ctx context.Context, id int64, title string) (Thread, error) {
	title, err := normalizeTitle(title, "")
	if err != nil {
		return Thread{}, err
	}
	return scanThread(s.pool.QueryRow(ctx,
		`UPDATE threads SET title = $2 WHERE id = $1 RETURNING `+threadColumns, id, title))
}
