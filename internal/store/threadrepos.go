package store

import (
	"context"
	"strings"

	"github.com/jackc/pgx/v5"
)

// AddThreadRepos records repos (owner/name, as the registry spells them) as
// the thread's, and returns those that were not already. by is who added them:
// a user, or the session.
func (s *Store) AddThreadRepos(ctx context.Context, threadID int64, repos []string, by string) ([]string, error) {
	var added []string
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for _, r := range repos {
			tag, err := tx.Exec(ctx, `
				INSERT INTO thread_repos (thread_id, repo, full_name, added_by) VALUES ($1, $2, $3, $4)
				ON CONFLICT (thread_id, repo) DO NOTHING`,
				threadID, strings.ToLower(r), r, by)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 1 {
				added = append(added, r)
			}
		}
		return nil
	})
	if pgCode(err) == pgForeignKeyViolation {
		return nil, ErrNotFound
	}
	return added, err
}

// ThreadRepos returns the thread's repos (owner/name), in the order they were
// added.
func (s *Store) ThreadRepos(ctx context.Context, threadID int64) ([]string, error) {
	rows, err := s.pool.Query(ctx,
		`SELECT full_name FROM thread_repos WHERE thread_id = $1 ORDER BY added_at, repo`, threadID)
	if err != nil {
		return nil, err
	}
	repos, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if repos == nil {
		repos = []string{}
	}
	return repos, err
}
