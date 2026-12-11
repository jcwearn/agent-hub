package store

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
)

// ErrNotFound is returned when a thread does not exist.
var ErrNotFound = errors.New("not found")

// ErrInvalidTitle is returned for a title that is blank or too long.
var ErrInvalidTitle = errors.New("title must be 1 to 200 characters")

// ErrInvalidModel is returned for a model name that is too long or has spaces.
var ErrInvalidModel = errors.New("model must be at most 100 characters, with no spaces")

// ErrInvalidMode is returned for a permission mode the hub does not offer.
var ErrInvalidMode = errors.New("mode must be default, acceptEdits, plan or auto")

// Permission modes a thread can be in. A new thread starts in ModeAcceptEdits.
const (
	ModeDefault     = "default"
	ModeAcceptEdits = "acceptEdits"
	ModePlan        = "plan"
	ModeAuto        = "auto"
)

// ValidMode reports whether mode is one the hub offers.
func ValidMode(mode string) bool {
	return mode == ModeDefault || mode == ModeAcceptEdits || mode == ModePlan || mode == ModeAuto
}

// MaxModelLen is the longest model name the schema accepts.
const MaxModelLen = 100

// MaxTitleLen is the longest title, in characters, the schema accepts.
const MaxTitleLen = 200

// DefaultTitle names a thread created without one.
const DefaultTitle = "New thread"

// Thread is one conversation. Model is the model pinned from the picker,
// empty for agent-config's default. Mode is the permission mode its sessions
// start in.
type Thread struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Model     string    `json:"model,omitempty"`
	Mode      string    `json:"mode"`
	CreatedBy string    `json:"createdBy"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

const threadColumns = `id, title, coalesce(model, ''), mode, created_by, created_at, updated_at`

func scanThread(row pgx.Row) (Thread, error) {
	var t Thread
	err := row.Scan(&t.ID, &t.Title, &t.Model, &t.Mode, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt)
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

// Thread returns one thread; a deleted thread is ErrNotFound.
func (s *Store) Thread(ctx context.Context, id int64) (Thread, error) {
	return scanThread(s.pool.QueryRow(ctx, `SELECT `+threadColumns+` FROM threads WHERE id = $1 AND deleted_at IS NULL`, id))
}

// ThreadAny returns one thread, deleted or not, and when it was deleted
// (nil if it was not).
func (s *Store) ThreadAny(ctx context.Context, id int64) (Thread, *time.Time, error) {
	var t Thread
	var deleted *time.Time
	err := s.pool.QueryRow(ctx, `SELECT `+threadColumns+`, deleted_at FROM threads WHERE id = $1`, id).
		Scan(&t.ID, &t.Title, &t.Model, &t.Mode, &t.CreatedBy, &t.CreatedAt, &t.UpdatedAt, &deleted)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, nil, ErrNotFound
	}
	return t, deleted, err
}

// Threads lists every thread not deleted, most recently updated first.
func (s *Store) Threads(ctx context.Context) ([]Thread, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+threadColumns+` FROM threads WHERE deleted_at IS NULL ORDER BY updated_at DESC, id DESC`)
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
		`UPDATE threads SET title = $2 WHERE id = $1 AND deleted_at IS NULL RETURNING `+threadColumns, id, title))
}

// SetThreadModel pins the thread's model; "" returns it to agent-config's
// default. Which names are valid is the SDK's call, not the store's.
func (s *Store) SetThreadModel(ctx context.Context, id int64, model string) (Thread, error) {
	model = strings.TrimSpace(model)
	if utf8.RuneCountInString(model) > MaxModelLen || strings.ContainsFunc(model, unicode.IsSpace) {
		return Thread{}, ErrInvalidModel
	}
	return scanThread(s.pool.QueryRow(ctx,
		`UPDATE threads SET model = nullif($2, '') WHERE id = $1 AND deleted_at IS NULL RETURNING `+threadColumns, id, model))
}

// SetThreadMode sets the permission mode the thread's sessions start in.
func (s *Store) SetThreadMode(ctx context.Context, id int64, mode string) (Thread, error) {
	if !ValidMode(mode) {
		return Thread{}, ErrInvalidMode
	}
	return scanThread(s.pool.QueryRow(ctx,
		`UPDATE threads SET mode = $2 WHERE id = $1 AND deleted_at IS NULL RETURNING `+threadColumns, id, mode))
}
