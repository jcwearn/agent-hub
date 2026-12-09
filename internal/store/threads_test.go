package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// openTestStore returns a migrated Store in a fresh schema, dropped after the
// test, so tests never see each other's rows.
func openTestStore(t *testing.T) *Store {
	t.Helper()
	ctx := t.Context()

	admin, err := pgx.Connect(ctx, testDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := "test_" + time.Now().Format("150405_000000000")
	quoted := pgx.Identifier{schema}.Sanitize()
	if _, err := admin.Exec(ctx, "CREATE SCHEMA "+quoted); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = admin.Exec(context.Background(), "DROP SCHEMA "+quoted+" CASCADE")
		_ = admin.Close(context.Background())
	})

	cfg, err := pgxpool.ParseConfig(testDatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	cfg.ConnConfig.RuntimeParams["search_path"] = schema
	s, err := openConfig(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	if err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMigrateIsIdempotent(t *testing.T) {
	s := openTestStore(t)
	if err := s.Migrate(t.Context()); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
}

func TestCreateThread(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()

	got, err := s.CreateThread(ctx, "  Bump   flux  ", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID == 0 || got.Title != "Bump flux" || got.CreatedBy != "me@example.com" {
		t.Fatalf("CreateThread = %+v", got)
	}

	blank, err := s.CreateThread(ctx, " ", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if blank.Title != DefaultTitle {
		t.Errorf("blank title = %q, want %q", blank.Title, DefaultTitle)
	}

	if _, err := s.CreateThread(ctx, strings.Repeat("é", MaxTitleLen+1), "me@example.com"); !errors.Is(err, ErrInvalidTitle) {
		t.Errorf("over-long title: err = %v, want ErrInvalidTitle", err)
	}
	if _, err := s.CreateThread(ctx, strings.Repeat("é", MaxTitleLen), "me@example.com"); err != nil {
		t.Errorf("title of exactly MaxTitleLen runes: %v", err)
	}
}

func TestThreadsNewestFirst(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()

	empty, err := s.Threads(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if empty == nil || len(empty) != 0 {
		t.Fatalf("Threads on an empty table = %#v, want an empty non-nil slice", empty)
	}

	for _, title := range []string{"first", "second", "third"} {
		if _, err := s.CreateThread(ctx, title, "me@example.com"); err != nil {
			t.Fatal(err)
		}
	}
	list, err := s.Threads(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, th := range list {
		titles = append(titles, th.Title)
	}
	if strings.Join(titles, ",") != "third,second,first" {
		t.Errorf("order = %v, want third,second,first", titles)
	}
}

func TestRenameThread(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()

	older, err := s.CreateThread(ctx, "older", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateThread(ctx, "newer", "me@example.com"); err != nil {
		t.Fatal(err)
	}

	renamed, err := s.RenameThread(ctx, older.ID, " renamed ")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Title != "renamed" {
		t.Errorf("title = %q", renamed.Title)
	}
	if !renamed.UpdatedAt.Equal(older.UpdatedAt) {
		t.Errorf("rename moved updated_at from %v to %v", older.UpdatedAt, renamed.UpdatedAt)
	}
	got, err := s.Thread(ctx, older.ID)
	if err != nil || got.Title != "renamed" {
		t.Errorf("Thread after rename = %+v, %v", got, err)
	}

	if _, err := s.RenameThread(ctx, older.ID, "  "); !errors.Is(err, ErrInvalidTitle) {
		t.Errorf("blank rename: err = %v, want ErrInvalidTitle", err)
	}
	if _, err := s.RenameThread(ctx, 999999, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("rename missing: err = %v, want ErrNotFound", err)
	}
	if _, err := s.Thread(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Errorf("Thread missing: err = %v, want ErrNotFound", err)
	}
}

func TestSetThreadModel(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)
	if th.Model != "" {
		t.Errorf("new thread model = %q, want default", th.Model)
	}

	got, err := s.SetThreadModel(ctx, th.ID, " claude-opus-5-5 ")
	if err != nil || got.Model != "claude-opus-5-5" {
		t.Errorf("SetThreadModel = %+v, %v", got, err)
	}
	if got, err := s.SetThreadModel(ctx, th.ID, ""); err != nil || got.Model != "" {
		t.Errorf("reset to default = %+v, %v", got, err)
	}
	for _, bad := range []string{"two words", strings.Repeat("m", MaxModelLen+1)} {
		if _, err := s.SetThreadModel(ctx, th.ID, bad); !errors.Is(err, ErrInvalidModel) {
			t.Errorf("model %q: err = %v, want ErrInvalidModel", bad, err)
		}
	}
	if _, err := s.SetThreadModel(ctx, 999999, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing thread: err = %v, want ErrNotFound", err)
	}
}

func TestSetThreadMode(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)
	if th.Mode != ModeAcceptEdits {
		t.Errorf("new thread mode = %q, want acceptEdits", th.Mode)
	}
	if got, err := s.SetThreadMode(ctx, th.ID, ModeAuto); err != nil || got.Mode != ModeAuto {
		t.Errorf("SetThreadMode auto = %+v, %v", got, err)
	}
	got, err := s.SetThreadMode(ctx, th.ID, ModePlan)
	if err != nil || got.Mode != ModePlan {
		t.Errorf("SetThreadMode = %+v, %v", got, err)
	}
	for _, bad := range []string{"", "bypassPermissions", "dontAsk", "Plan"} {
		if _, err := s.SetThreadMode(ctx, th.ID, bad); !errors.Is(err, ErrInvalidMode) {
			t.Errorf("mode %q: err = %v, want ErrInvalidMode", bad, err)
		}
	}
	if _, err := s.SetThreadMode(ctx, 999999, ModePlan); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing thread: %v", err)
	}
	// The schema refuses what the method would.
	if _, err := s.pool.Exec(ctx, `UPDATE threads SET mode = 'bypassPermissions' WHERE id = $1`, th.ID); err == nil {
		t.Error("the schema accepted bypassPermissions")
	}
}
