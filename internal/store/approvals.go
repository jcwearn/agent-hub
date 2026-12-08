package store

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Approval states.
const (
	ApprovalPending  = "pending"
	ApprovalApproved = "approved"
	ApprovalRejected = "rejected"
	ApprovalUsed     = "used"
)

// GitHub actions an approval can cover.
const (
	ActionPush     = "push"
	ActionLabel    = "label"
	ActionClose    = "close"
	ActionWorkflow = "workflow"
)

// ValidAction reports whether a is a GitHub action an approval can cover.
func ValidAction(a string) bool {
	return a == ActionPush || a == ActionLabel || a == ActionClose || a == ActionWorkflow
}

// GrantKey is what a grant covers, and what the github-proxy asks for: an
// action in a repo (owner/name), on a target. A grant with an empty target
// covers any target of its action in the repo; a key with an empty target is
// covered only by such a grant.
type GrantKey struct {
	Action string `json:"action"`
	Repo   string `json:"repo"`
	Target string `json:"target"`
}

// Approval is one github_action approval.
type Approval struct {
	ID        int64  `json:"id"`
	ThreadID  int64  `json:"threadId"`
	RequestID string `json:"requestId"`
	Status    string `json:"status"`
	GrantKey
	Summary   string     `json:"summary"`
	DecidedBy string     `json:"decidedBy,omitempty"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
}

// ApprovalRequest is one action a permission card asks about.
type ApprovalRequest struct {
	GrantKey
	Summary string
}

// RequestApprovals records the actions a permission card asks about, as
// pending. Recording the same card again changes nothing.
func (s *Store) RequestApprovals(ctx context.Context, threadID int64, requestID string, reqs []ApprovalRequest) error {
	if requestID == "" {
		return errors.New("approvals: a request id is required")
	}
	return pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		for i, r := range reqs {
			if _, err := tx.Exec(ctx, `
				INSERT INTO approvals (thread_id, kind, request_id, idx, action, repo, target, summary)
				VALUES ($1, 'github_action', $2, $3, $4, $5, $6, $7)
				ON CONFLICT (request_id, idx) DO NOTHING`,
				threadID, requestID, i, r.Action, strings.ToLower(r.Repo), r.Target, r.Summary); err != nil {
				if pgCode(err) == "23503" {
					return ErrNotFound
				}
				return err
			}
		}
		return nil
	})
}

const approvalColumns = `id, thread_id, request_id, status, action, repo, target, summary, coalesce(decided_by, ''), expires_at`

func scanApprovals(rows pgx.Rows) ([]Approval, error) {
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (Approval, error) {
		var a Approval
		err := row.Scan(&a.ID, &a.ThreadID, &a.RequestID, &a.Status, &a.Action, &a.Repo, &a.Target, &a.Summary, &a.DecidedBy, &a.ExpiresAt)
		return a, err
	})
}

// DecideApprovals settles a card's pending approvals: approved ones become
// grants valid for ttl. It returns the approvals it changed; a card with none
// (or already decided) changes nothing.
func (s *Store) DecideApprovals(ctx context.Context, threadID int64, requestID string, approve bool, by string, ttl time.Duration) ([]Approval, error) {
	status := ApprovalRejected
	var expires *time.Time
	if approve {
		status = ApprovalApproved
		t := time.Now().Add(ttl)
		expires = &t
	}
	rows, err := s.pool.Query(ctx, `
		UPDATE approvals SET status = $3, decided_by = $4, decided_at = now(), expires_at = $5
		WHERE thread_id = $1 AND request_id = $2 AND status = 'pending'
		RETURNING `+approvalColumns,
		threadID, requestID, status, by, expires)
	if err != nil {
		return nil, err
	}
	return scanApprovals(rows)
}

// UseGrants finds an unexpired grant of the thread's for every key, each a
// different grant, and marks them all used, or none if any key has no
// grant. It returns the grants used.
func (s *Store) UseGrants(ctx context.Context, threadID int64, keys []GrantKey) ([]Approval, bool, error) {
	if len(keys) == 0 {
		return nil, false, nil
	}
	var used []Approval
	ok := false
	err := pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		ids := []int64{}
		for _, k := range keys {
			var id int64
			// The exact target first, so a grant for one PR is not spent
			// where a grant for any would do.
			err := tx.QueryRow(ctx, `
				SELECT id FROM approvals
				WHERE thread_id = $1 AND status = 'approved' AND expires_at > now()
				  AND action = $2 AND repo = $3 AND (target = $4 OR target = '')
				  AND NOT (id = ANY($5))
				ORDER BY (target = '') , id
				LIMIT 1 FOR UPDATE SKIP LOCKED`,
				threadID, k.Action, strings.ToLower(k.Repo), k.Target, ids).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return nil
			}
			if err != nil {
				return err
			}
			ids = append(ids, id)
		}
		rows, err := tx.Query(ctx, `
			UPDATE approvals SET status = 'used', used_at = now()
			WHERE id = ANY($1) RETURNING `+approvalColumns, ids)
		if err != nil {
			return err
		}
		if used, err = scanApprovals(rows); err != nil {
			return err
		}
		ok = true
		return nil
	})
	if err != nil || !ok {
		return nil, false, err
	}
	return used, true, nil
}
