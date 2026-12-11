package store

import (
	"crypto/sha256"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

func newThread(t *testing.T, s *Store) Thread {
	t.Helper()
	th, err := s.CreateThread(t.Context(), "", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	return th
}

func hashOf(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func newSession(t *testing.T, s *Store, threadID int64, token string) Session {
	t.Helper()
	sess, err := s.CreateSession(t.Context(), threadID, "session-pod", hashOf(token))
	if err != nil {
		t.Fatal(err)
	}
	return sess
}

func TestSessionLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)

	sess := newSession(t, s, th.ID, "token-1")
	if sess.State != SessionStarting || !sess.Live() {
		t.Fatalf("new session = %+v", sess)
	}
	if _, err := s.CreateSession(ctx, th.ID, "other", hashOf("token-2")); !errors.Is(err, ErrSessionLive) {
		t.Errorf("second live session: err = %v, want ErrSessionLive", err)
	}
	if _, err := s.CreateSession(ctx, 999999, "pod", hashOf("token-3")); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing thread: err = %v, want ErrNotFound", err)
	}
	if _, err := s.CreateSession(ctx, th.ID, "pod", []byte("short")); err == nil {
		t.Error("a hash that is not 32 bytes was accepted")
	}

	got, err := s.SessionByTokenHash(ctx, hashOf("token-1"))
	if err != nil || got.ID != sess.ID {
		t.Fatalf("SessionByTokenHash = %+v, %v", got, err)
	}
	if _, err := s.SessionByTokenHash(ctx, hashOf("wrong")); !errors.Is(err, ErrNotFound) {
		t.Errorf("wrong token: err = %v, want ErrNotFound", err)
	}

	running, err := s.SetSessionState(ctx, sess.ID, SessionRunning)
	if err != nil || running.State != SessionRunning || running.LastActive.Before(sess.LastActive) {
		t.Fatalf("SetSessionState = %+v, %v", running, err)
	}
	if _, err := s.SetSessionState(ctx, sess.ID, SessionStopped); err == nil {
		t.Error("SetSessionState accepted a final state")
	}
	if live, err := s.LiveSession(ctx, th.ID); err != nil || live.ID != sess.ID {
		t.Errorf("LiveSession = %+v, %v", live, err)
	}

	ended, err := s.EndSession(ctx, sess.ID, SessionCrashed, "OOMKilled")
	if err != nil || ended.State != SessionCrashed || ended.StoppedReason != "OOMKilled" || ended.StoppedAt == nil {
		t.Fatalf("EndSession = %+v, %v", ended, err)
	}
	if _, err := s.SessionByTokenHash(ctx, hashOf("token-1")); !errors.Is(err, ErrNotFound) {
		t.Errorf("token of an ended session: err = %v, want ErrNotFound", err)
	}
	if _, err := s.TouchSession(ctx, sess.ID); !errors.Is(err, ErrSessionEnded) {
		t.Errorf("touch ended: err = %v, want ErrSessionEnded", err)
	}
	if _, err := s.EndSession(ctx, sess.ID, SessionStopped, ""); !errors.Is(err, ErrSessionEnded) {
		t.Errorf("end twice: err = %v, want ErrSessionEnded", err)
	}
	if _, err := s.TouchSession(ctx, 999999); !errors.Is(err, ErrNotFound) {
		t.Errorf("touch missing: err = %v, want ErrNotFound", err)
	}
	if _, err := s.LiveSession(ctx, th.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("LiveSession after end: err = %v, want ErrNotFound", err)
	}

	// The thread can start again, and the new session gets a new token.
	next := newSession(t, s, th.ID, "token-4")
	if next.ID == sess.ID {
		t.Error("resumed thread reused the old session row")
	}
}

func TestLiveSessionsLeastRecentlyActiveFirst(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()

	a := newSession(t, s, newThread(t, s).ID, "a")
	b := newSession(t, s, newThread(t, s).ID, "b")
	c := newSession(t, s, newThread(t, s).ID, "c")
	if _, err := s.TouchSession(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EndSession(ctx, b.ID, SessionStopped, "idle"); err != nil {
		t.Fatal(err)
	}

	live, err := s.LiveSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(live) != 2 || live[0].ID != c.ID || live[1].ID != a.ID {
		t.Errorf("LiveSessions = %+v, want c then a", live)
	}
}

// The store is handed only a sha256, and the schema refuses anything else, so
// a bearer token can never be read back out of the database.
func TestOnlyTokenHashIsStored(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)
	const token = "plaintext-bearer-token-value"
	newSession(t, s, th.ID, token)

	var row string
	if err := s.pool.QueryRow(ctx, `SELECT row_to_json(sessions)::text FROM sessions`).Scan(&row); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(row, token) {
		t.Errorf("session row contains the token: %s", row)
	}

	other := newThread(t, s)
	if _, err := s.pool.Exec(ctx,
		`INSERT INTO sessions (thread_id, pod, token_hash) VALUES ($1, 'pod', $2)`, other.ID, []byte(token)); err == nil {
		t.Error("schema accepted a token_hash that is not 32 bytes")
	}
}

func TestStalledSessions(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	// age moves a thread's events and its sessions' starts back by d.
	age := func(threadID int64, d time.Duration) {
		t.Helper()
		secs := d.Seconds()
		if _, err := s.pool.Exec(ctx, `UPDATE events SET created_at = created_at - make_interval(secs => $2) WHERE thread_id = $1`, threadID, secs); err != nil {
			t.Fatal(err)
		}
		if _, err := s.pool.Exec(ctx, `UPDATE sessions SET started_at = started_at - make_interval(secs => $2) WHERE thread_id = $1`, threadID, secs); err != nil {
			t.Fatal(err)
		}
	}
	running := func(threadID int64, token string) Session {
		t.Helper()
		sess := newSession(t, s, threadID, token)
		if _, err := s.SetSessionState(ctx, sess.ID, SessionRunning); err != nil {
			t.Fatal(err)
		}
		return sess
	}
	event := func(threadID int64, kind, payload string) {
		t.Helper()
		if _, err := s.AppendEvent(ctx, threadID, nil, kind, []byte(payload)); err != nil {
			t.Fatal(err)
		}
	}

	// Working: a fresh SDK message.
	working := newThread(t, s)
	running(working.ID, "working")
	event(working.ID, "sdk", `{"type":"tool_progress"}`)

	// Quiet for two hours after an SDK message.
	quiet := newThread(t, s)
	quietSess := running(quiet.ID, "quiet")
	event(quiet.ID, "sdk", `{"type":"assistant"}`)
	event(quiet.ID, "workspace", `{}`) // a reconnect is not activity
	age(quiet.ID, 2*time.Hour)

	// Parked on an open card for two hours.
	parked := newThread(t, s)
	parkedSess := running(parked.ID, "parked")
	event(parked.ID, "permission_request", `{"id":"card-1"}`)
	age(parked.ID, 2*time.Hour)

	// A card answered, then quiet: stalled, but not on a card.
	answered := newThread(t, s)
	answeredSess := running(answered.ID, "answered")
	event(answered.ID, "permission_request", `{"id":"card-2"}`)
	event(answered.ID, "permission_decision", `{"id":"card-2","allow":true}`)
	age(answered.ID, 2*time.Hour)

	// An earlier session's open card, and a new session that just started.
	fresh := newThread(t, s)
	old := running(fresh.ID, "old")
	event(fresh.ID, "permission_request", `{"id":"card-3"}`)
	if _, err := s.EndSession(ctx, old.ID, SessionStopped, "stopped"); err != nil {
		t.Fatal(err)
	}
	age(fresh.ID, 2*time.Hour)
	running(fresh.ID, "new")

	// Idle for two hours: the idle rule's, not this one's.
	idle := newThread(t, s)
	newSession(t, s, idle.ID, "idle")
	age(idle.ID, 2*time.Hour)
	if _, err := s.pool.Exec(ctx, `UPDATE sessions SET state = 'idle' WHERE thread_id = $1`, idle.ID); err != nil {
		t.Fatal(err)
	}

	got, err := s.StalledSessions(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	want := []StalledSession{{ID: quietSess.ID}, {ID: parkedSess.ID, CardOpen: true}, {ID: answeredSess.ID}}
	if !slices.Equal(got, want) {
		t.Errorf("StalledSessions = %+v, want %+v", got, want)
	}
}
