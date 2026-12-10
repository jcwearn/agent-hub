package store

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func secretCard(threadID int64, id, path, status string) SecretRequest {
	return SecretRequest{
		ThreadID: threadID, RequestID: id, Repo: "octo/cluster", Branch: "agent/demo", Path: path,
		Namespace: "demo", Names: []string{"demo-app"}, Commit: "head1", MergeBase: "base1", MainCommit: "main1",
		Digest: "d1", Status: status,
		Keys: []SecretKey{{Name: "demo.demo-app.TOKEN", Store: "bitwarden", Class: "own", Description: "API token", Kind: "random"}},
	}
}

func TestSecretRequests(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)

	r, ev, err := s.RaiseSecretRequest(ctx, secretCard(a.ID, "s1", "apps/demo/externalsecret.yaml", SecretPending))
	if err != nil {
		t.Fatal(err)
	}
	if r.ID == 0 || r.Status != SecretPending || r.Keys[0].Kind != "random" || r.Names[0] != "demo-app" || r.MainCommit != "main1" {
		t.Errorf("raised = %+v", r)
	}
	if ev.Kind != EventSecretRequest || ev.ThreadID != a.ID {
		t.Errorf("event = %+v", ev)
	}
	got, err := s.SecretRequest(ctx, a.ID, "s1")
	if err != nil || got.Digest != "d1" || got.Keys[0].Description != "API token" {
		t.Errorf("SecretRequest = %+v, %v", got, err)
	}
	if _, err := s.SecretRequest(ctx, b.ID, "s1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("another thread's card: %v", err)
	}

	// One open card per file, even from another thread.
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(b.ID, "s2", "apps/demo/externalsecret.yaml", SecretPending)); !errors.Is(err, ErrSecretOpen) {
		t.Errorf("second card for the file: %v", err)
	}
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(999999, "s3", "apps/x/x.yaml", SecretPending)); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown thread: %v", err)
	}
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(a.ID, "s3", "apps/x/x.yaml", SecretCreated)); err == nil {
		t.Error("raised as created")
	}

	compose := func(r SecretRequest) string { return "card " + r.RequestID + ": " + r.Status + " " + r.Reason }

	// Approve applies only to a card that needs approval.
	if _, _, _, err := s.DecideSecretRequest(ctx, a.ID, "s1", SecretApprove, "", "c1", "me", compose); !errors.Is(err, ErrSecretState) {
		t.Errorf("approve a pending card: %v", err)
	}
	if _, _, _, err := s.DecideSecretRequest(ctx, b.ID, "s1", SecretCreated, "", "c1", "me", compose); !errors.Is(err, ErrNotFound) {
		t.Errorf("another thread's card: %v", err)
	}
	created, msg, events, err := s.DecideSecretRequest(ctx, a.ID, "s1", SecretCreated, "", "head2", "me", compose)
	if err != nil {
		t.Fatal(err)
	}
	if created.Status != SecretCreated || created.DecidedBy != "me" || created.CheckedCommit != "head2" ||
		created.MessageID == nil || msg == nil || *created.MessageID != msg.ID {
		t.Errorf("created = %+v", created)
	}
	if msg.Text != "card s1: created " || msg.State != MessageQueued || msg.CreatedBy != "me" {
		t.Errorf("message = %+v", msg)
	}
	if len(events) != 2 || events[0].Kind != EventUserMessage || events[1].Kind != EventSecretDecision {
		t.Errorf("events = %+v", events)
	}
	for _, resp := range []string{SecretCreated, SecretDecline, SecretApprove} {
		if _, _, _, err := s.DecideSecretRequest(ctx, a.ID, "s1", resp, "not_now", "", "me", compose); !errors.Is(err, ErrSecretState) {
			t.Errorf("%s after created: %v", resp, err)
		}
	}

	// The file is free again once its card is answered.
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(a.ID, "s4", "apps/demo/externalsecret.yaml", SecretNeedsApproval)); err != nil {
		t.Fatal(err)
	}
	approved, msg, events, err := s.DecideSecretRequest(ctx, a.ID, "s4", SecretApprove, "", "head3", "me", compose)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != SecretPending || approved.ApprovedBy != "me" || approved.DecidedBy != "" || approved.CheckedCommit != "head3" || msg != nil {
		t.Errorf("approved = %+v, %+v", approved, msg)
	}
	if len(events) != 1 || events[0].Kind != EventSecretDecision {
		t.Errorf("approve events = %+v", events)
	}

	// Declined needs a reason from the list, and works at either stage.
	if _, _, _, err := s.DecideSecretRequest(ctx, a.ID, "s4", SecretDecline, "my value is hunter2", "", "me", compose); err == nil || errors.Is(err, ErrSecretState) {
		t.Errorf("free-text reason: %v", err)
	}
	declined, msg, _, err := s.DecideSecretRequest(ctx, a.ID, "s4", SecretDecline, "use_handoff", "", "me", compose)
	if err != nil {
		t.Fatal(err)
	}
	if declined.Status != SecretDeclined || declined.Reason != "use_handoff" || msg == nil || msg.Text != "card s4: declined use_handoff" {
		t.Errorf("declined = %+v, %+v", declined, msg)
	}
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(a.ID, "s5", "apps/demo/externalsecret.yaml", SecretNeedsApproval)); err != nil {
		t.Fatal(err)
	}
	if d, _, _, err := s.DecideSecretRequest(ctx, a.ID, "s5", SecretDecline, "wrong_keys", "", "me", compose); err != nil || d.Status != SecretDeclined {
		t.Errorf("decline at the approval stage = %+v, %v", d, err)
	}
	if _, _, _, err := s.DecideSecretRequest(ctx, a.ID, "s5", "maybe", "", "", "me", compose); err == nil {
		t.Error("unknown response accepted")
	}
}

func TestSecretRequestLimit(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)
	for i, p := range []string{"apps/a/x.yaml", "apps/b/x.yaml", "apps/c/x.yaml"} {
		if _, _, err := s.RaiseSecretRequest(ctx, secretCard(a.ID, "l"+string(rune('0'+i)), p, SecretPending)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(a.ID, "l9", "apps/d/x.yaml", SecretPending)); !errors.Is(err, ErrSecretLimit) {
		t.Errorf("fourth open card: %v", err)
	}
	// The limit is per thread.
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(b.ID, "l8", "apps/d/x.yaml", SecretPending)); err != nil {
		t.Errorf("another thread: %v", err)
	}
	// An answered card frees a slot.
	if _, _, _, err := s.DecideSecretRequest(ctx, a.ID, "l0", SecretDecline, "not_now", "", "me", func(SecretRequest) string { return "x" }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(a.ID, "l9", "apps/e/x.yaml", SecretPending)); err != nil {
		t.Errorf("after an answer: %v", err)
	}
}

// No column of secret_requests is meant for a secret value.
func TestSecretRequestsHaveNoValueColumn(t *testing.T) {
	s := openTestStore(t)
	rows, err := s.pool.Query(t.Context(), `SELECT column_name FROM information_schema.columns WHERE table_name = 'secret_requests'`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			t.Fatal(err)
		}
		n++
		for _, bad := range []string{"value", "secret", "password", "token", "plaintext"} {
			if strings.Contains(c, bad) {
				t.Errorf("column %s looks like it holds a value", c)
			}
		}
	}
	if n == 0 {
		t.Error("no columns found")
	}
	// The decline reason cannot hold free text.
	_, err = s.pool.Exec(t.Context(), `INSERT INTO secret_requests (thread_id, request_id, repo, branch, path, namespace,
		names, commit_sha, merge_base, main_commit, digest, keys, status, reason, decided_by)
		VALUES ($1, 'x', 'r', 'b', 'p', 'n', '[]', 'c', 'm', 'mc', 'd', '[]', 'declined', 'pasted value', 'me')`, newThread(t, s).ID)
	if err == nil {
		t.Error("a free-text reason was stored")
	}
}

func TestSecretSyncedNotified(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a := newThread(t, s)
	compose := func(SecretRequest) string { return "x" }
	raise := func(id, path string) {
		t.Helper()
		if _, _, err := s.RaiseSecretRequest(ctx, secretCard(a.ID, id, path, SecretPending)); err != nil {
			t.Fatal(err)
		}
	}
	raise("w1", "apps/a/x.yaml")
	raise("w2", "apps/b/x.yaml")
	raise("w3", "apps/c/x.yaml")
	for _, id := range []string{"w1", "w2"} {
		if _, _, _, err := s.DecideSecretRequest(ctx, a.ID, id, SecretCreated, "", "head1", "me", compose); err != nil {
			t.Fatal(err)
		}
	}
	// w2 was decided long ago, out of the window; w3 is still pending.
	if _, err := s.pool.Exec(ctx, `UPDATE secret_requests SET decided_at = now() - interval '40 days' WHERE request_id = 'w2'`); err != nil {
		t.Fatal(err)
	}
	watched, err := s.WatchedSecrets(ctx, time.Now().AddDate(0, 0, -30))
	if err != nil || len(watched) != 1 || watched[0].RequestID != "w1" || watched[0].CreatedAt.IsZero() {
		t.Fatalf("watched = %+v, %v", watched, err)
	}

	r, msg, events, err := s.NotifySecretSynced(ctx, a.ID, "w1", 12, true, "PR #12 merged", "agent-hub")
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != SecretSyncedNotified || msg.Text != "PR #12 merged" || msg.CreatedBy != "agent-hub" || msg.State != MessageQueued {
		t.Errorf("card %+v, message %+v", r, msg)
	}
	if r.MessageID == nil || *r.MessageID == msg.ID {
		t.Errorf("message_id should stay the Created answer's: %v", r.MessageID)
	}
	if len(events) != 2 || events[0].Kind != EventUserMessage || events[1].Kind != EventSecretSynced ||
		!strings.Contains(string(events[1].Payload), `"prNumber": 12`) || !strings.Contains(string(events[1].Payload), `"changed": true`) {
		t.Errorf("events = %+v", events)
	}
	var pr int
	if err := s.pool.QueryRow(ctx, `SELECT pr_number FROM secret_requests WHERE request_id = 'w1'`).Scan(&pr); err != nil || pr != 12 {
		t.Errorf("pr_number = %d, %v", pr, err)
	}
	// Once only, and only from created.
	for _, id := range []string{"w1", "w3"} {
		if _, _, _, err := s.NotifySecretSynced(ctx, a.ID, id, 12, false, "again", "agent-hub"); !errors.Is(err, ErrSecretState) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if _, _, _, err := s.NotifySecretSynced(ctx, a.ID, "nope", 12, false, "x", "agent-hub"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
	if w, _ := s.WatchedSecrets(ctx, time.Now().AddDate(0, 0, -30)); len(w) != 0 {
		t.Errorf("still watched: %+v", w)
	}
}
