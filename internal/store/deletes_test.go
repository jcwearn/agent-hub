package store

import (
	"errors"
	"slices"
	"testing"
	"time"
)

// seedThread gives a thread a row in every table that holds thread rows.
func seedThread(t *testing.T, s *Store, th Thread, tag string) {
	t.Helper()
	ctx := t.Context()
	img, err := s.CreateAttachment(ctx, th.ID, "shot.png", "image/png", []byte("png"), "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.CreateMessage(ctx, th.ID, "11111111-1111-4111-8111-11111111111"+tag, "hi", "me", []int64{img.ID}); err != nil {
		t.Fatal(err)
	}
	sess := newSession(t, s, th.ID, "token-"+tag)
	if _, _, err := s.StartTurn(ctx, sess.ID, StartedByAgent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndSession(ctx, sess.ID, SessionStopped, "done"); err != nil {
		t.Fatal(err)
	}
	if err := s.RaiseHandoff(ctx, Handoff{ThreadID: th.ID, RequestID: "card-" + tag, Title: "t", Why: "w", Expected: "e"}); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestApprovals(ctx, th.ID, "req-"+tag, []ApprovalRequest{
		{GrantKey: GrantKey{Action: "push", Repo: "octo/app", Target: "refs/heads/x"}, Summary: "push x"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DecideApprovals(ctx, th.ID, "req-"+tag, true, "me", time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.RaiseSecretRequest(ctx, secretCard(th.ID, "s-"+tag, "apps/"+tag+"/externalsecret.yaml", SecretPending)); err != nil {
		t.Fatal(err)
	}
	compose := func(SecretRequest) string { return "created" }
	if _, _, _, err := s.DecideSecretRequest(ctx, th.ID, "s-"+tag, SecretCreated, "", "c1", "me", compose); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddThreadRepos(ctx, th.ID, []string{"octo/app"}, "me"); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordAgentRef(ctx, "octo/app", "refs/heads/agent/"+tag, th.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Audit(ctx, AuditEvent{Actor: "me", Kind: "test", ThreadID: &th.ID}); err != nil {
		t.Fatal(err)
	}
}

// rowsOf counts a thread's rows in each table that holds them, and the audit log.
func rowsOf(t *testing.T, s *Store, threadID int64) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, table := range append(slices.Clone(purgeOrder), "audit_events") {
		var n int
		if err := s.pool.QueryRow(t.Context(), `SELECT count(*) FROM `+table+` WHERE thread_id = $1`, threadID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		out[table] = n
	}
	var n int
	_ = s.pool.QueryRow(t.Context(), `SELECT count(*) FROM threads WHERE id = $1`, threadID).Scan(&n)
	out["threads"] = n
	return out
}

func TestDeletedThreadIsHiddenAndInert(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)
	seedThread(t, s, a, "a")
	if _, err := s.ScheduleResume(ctx, a.ID, 3, func(int) (time.Time, bool) { return time.Now().Add(-time.Minute), true }); err != nil {
		t.Fatal(err)
	}

	if _, err := s.DeleteThread(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteThread(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deleted twice: %v", err)
	}

	notFound := map[string]error{}
	_, notFound["Thread"] = s.Thread(ctx, a.ID)
	_, notFound["RenameThread"] = s.RenameThread(ctx, a.ID, "x")
	_, notFound["SetThreadModel"] = s.SetThreadModel(ctx, a.ID, "m")
	_, notFound["SetThreadMode"] = s.SetThreadMode(ctx, a.ID, ModePlan)
	_, notFound["AppendEvent"] = s.AppendEvent(ctx, a.ID, nil, "x", []byte(`{}`))
	_, notFound["CreateSession"] = s.CreateSession(ctx, a.ID, "pod", hashOf("again"))
	_, notFound["ScheduleResume"] = s.ScheduleResume(ctx, a.ID, 3, func(int) (time.Time, bool) { return time.Now(), true })
	_, notFound["RescheduleResume"] = s.RescheduleResume(ctx, a.ID, time.Now())
	notFound["ClaimResume"] = s.ClaimResume(ctx, a.ID)
	_, _, notFound["RaiseSecretRequest"] = s.RaiseSecretRequest(ctx, secretCard(a.ID, "s-new", "apps/new/externalsecret.yaml", SecretPending))
	_, notFound["SetTitleIfDefault"] = s.SetTitleIfDefault(ctx, a.ID, "x")
	for name, err := range notFound {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s on a deleted thread: %v, want ErrNotFound", name, err)
		}
	}

	threads, _ := s.Threads(ctx)
	if len(threads) != 1 || threads[0].ID != b.ID {
		t.Errorf("Threads = %+v", threads)
	}
	if due, _ := s.DueResumes(ctx, time.Now()); len(due) != 0 {
		t.Errorf("DueResumes = %v", due)
	}
	if refs, _ := s.RecentAgentRefs(ctx, time.Hour); len(refs) != 0 {
		t.Errorf("RecentAgentRefs = %+v", refs)
	}
	if cards, _ := s.WatchedSecrets(ctx, time.Now().Add(-time.Hour)); len(cards) != 0 {
		t.Errorf("WatchedSecrets = %+v", cards)
	}
	deleted, _ := s.DeletedThreads(ctx)
	if len(deleted) != 1 || deleted[0].ID != a.ID || deleted[0].DeletedAt.IsZero() {
		t.Errorf("DeletedThreads = %+v", deleted)
	}
	if th, at, err := s.ThreadAny(ctx, a.ID); err != nil || th.ID != a.ID || at == nil {
		t.Errorf("ThreadAny = %+v, %v, %v", th, at, err)
	}

	restored, err := s.RestoreThread(ctx, a.ID)
	if err != nil || restored.ID != a.ID {
		t.Fatalf("RestoreThread = %+v, %v", restored, err)
	}
	if _, err := s.RestoreThread(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("restored twice: %v", err)
	}
	if _, err := s.Thread(ctx, a.ID); err != nil {
		t.Errorf("Thread after restore: %v", err)
	}
	if _, err := s.AppendEvent(ctx, a.ID, nil, "x", []byte(`{}`)); err != nil {
		t.Errorf("AppendEvent after restore: %v", err)
	}
	if _, ok, err := s.UseGrants(ctx, a.ID, []GrantKey{{Action: "push", Repo: "octo/app", Target: "refs/heads/x"}}); err != nil || ok {
		t.Errorf("a grant approved before the delete still works after the restore: %v, %v", ok, err)
	}
	newSession(t, s, a.ID, "after-restore")
	if th, at, _ := s.ThreadAny(ctx, a.ID); at != nil || th.ID != a.ID {
		t.Errorf("ThreadAny after restore: deleted at %v", at)
	}
}

func TestDeleteThreadRefusesALiveSession(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a := newThread(t, s)
	newSession(t, s, a.ID, "live")
	if _, err := s.DeleteThread(ctx, a.ID); !errors.Is(err, ErrSessionLive) {
		t.Fatalf("DeleteThread = %v, want ErrSessionLive", err)
	}
	if _, err := s.Thread(ctx, a.ID); err != nil {
		t.Errorf("the thread went anyway: %v", err)
	}
}

func TestPurgeThread(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b, c := newThread(t, s), newThread(t, s), newThread(t, s)
	seedThread(t, s, a, "a")
	seedThread(t, s, b, "b")
	before := rowsOf(t, s, b.ID)
	for table, n := range rowsOf(t, s, a.ID) {
		if n == 0 {
			t.Fatalf("the seed left %s empty", table)
		}
	}

	if _, err := s.PurgeThread(ctx, a.ID, 0); !errors.Is(err, ErrNotFound) {
		t.Errorf("purging a thread not deleted: %v", err)
	}
	if _, err := s.DeleteThread(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeleteThread(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if ids, _ := s.PurgeableThreads(ctx, time.Hour, 10); len(ids) != 0 {
		t.Errorf("PurgeableThreads(1h) = %v", ids)
	}
	if _, err := s.PurgeThread(ctx, a.ID, time.Hour); !errors.Is(err, ErrNotFound) {
		t.Errorf("purging a thread deleted just now: %v", err)
	}
	if ids, _ := s.PurgeableThreads(ctx, 0, 1); !slices.Equal(ids, []int64{a.ID}) {
		t.Errorf("PurgeableThreads(0, 1) = %v", ids)
	}

	purged, err := s.PurgeThread(ctx, a.ID, 0)
	if err != nil || purged.ID != a.ID {
		t.Fatalf("PurgeThread = %+v, %v", purged, err)
	}
	for table, n := range rowsOf(t, s, a.ID) {
		want := 0
		if table == "audit_events" {
			want = 1
		}
		if n != want {
			t.Errorf("%s has %d rows of the purged thread, want %d", table, n, want)
		}
	}
	if after := rowsOf(t, s, b.ID); !mapsEqual(after, before) {
		t.Errorf("another thread's rows changed: %v, was %v", after, before)
	}
	if _, _, err := s.ThreadAny(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("ThreadAny after purge: %v", err)
	}
	if _, err := s.RestoreThread(ctx, a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("restoring a purged thread: %v", err)
	}
}

func mapsEqual(a, b map[string]int) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// A session start that waits on a delete in flight sees the delete once it
// commits, instead of starting a session on the deleted thread.
func TestCreateSessionWaitsForADeleteInFlight(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a := newThread(t, s)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR UPDATE`, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `UPDATE threads SET deleted_at = now() WHERE id = $1`, a.ID); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := s.CreateSession(ctx, a.ID, "pod", hashOf("racer"))
		done <- err
	}()
	select {
	case err := <-done:
		t.Fatalf("CreateSession did not wait for the delete: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; !errors.Is(err, ErrNotFound) {
		t.Errorf("CreateSession after the delete committed = %v, want ErrNotFound", err)
	}
	var n int
	_ = s.pool.QueryRow(ctx, `SELECT count(*) FROM sessions WHERE thread_id = $1`, a.ID).Scan(&n)
	if n != 0 {
		t.Errorf("%d sessions on the deleted thread", n)
	}
}
