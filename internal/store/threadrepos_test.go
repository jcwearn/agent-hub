package store

import (
	"errors"
	"slices"
	"testing"
)

func TestThreadRepos(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)

	if repos, err := s.ThreadRepos(ctx, a.ID); err != nil || len(repos) != 0 || repos == nil {
		t.Fatalf("no repos = %#v, %v", repos, err)
	}
	added, err := s.AddThreadRepos(ctx, a.ID, []string{"Octo/App", "octo/infra"}, "me")
	if err != nil || !slices.Equal(added, []string{"Octo/App", "octo/infra"}) {
		t.Fatalf("added = %v, %v", added, err)
	}
	// Again, in any case: only the new one counts.
	added, err = s.AddThreadRepos(ctx, a.ID, []string{"octo/app", "octo/docs"}, "session")
	if err != nil || !slices.Equal(added, []string{"octo/docs"}) {
		t.Fatalf("added again = %v, %v", added, err)
	}
	if repos, _ := s.ThreadRepos(ctx, a.ID); !slices.Equal(repos, []string{"Octo/App", "octo/infra", "octo/docs"}) {
		t.Errorf("repos = %v", repos)
	}
	if repos, _ := s.ThreadRepos(ctx, b.ID); len(repos) != 0 {
		t.Errorf("another thread's repos = %v", repos)
	}
	if _, err := s.AddThreadRepos(ctx, 999999, []string{"octo/app"}, "me"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown thread: %v", err)
	}
	if _, err := s.AddThreadRepos(ctx, a.ID, []string{"no-slash"}, "me"); err == nil {
		t.Error("recorded a repo without an owner")
	}
}
