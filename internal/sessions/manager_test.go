package sessions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/jcwearn/agent-hub/internal/store"
)

// fakeStore keeps sessions, turns, events and audit rows in memory, with the
// same rules as the real store where the manager depends on them.
type fakeStore struct {
	mu       sync.Mutex
	threads  map[int64]store.Thread
	deleted  map[int64]time.Time
	sessions []store.Session
	// stalled is what StalledSessions reports, by session id.
	stalled map[int64]bool
	hashes  map[int64][]byte
	turns   []store.Turn
	events  []store.Event
	audit   []store.AuditEvent
}

func newFakeStore(threadIDs ...int64) *fakeStore {
	f := &fakeStore{threads: map[int64]store.Thread{}, deleted: map[int64]time.Time{}, hashes: map[int64][]byte{}}
	for _, id := range threadIDs {
		f.threads[id] = store.Thread{ID: id, UpdatedAt: time.Now()}
	}
	return f
}

func (f *fakeStore) Thread(_ context.Context, id int64) (store.Thread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.threads[id]
	if _, gone := f.deleted[id]; !ok || gone {
		return store.Thread{}, store.ErrNotFound
	}
	return t, nil
}

func (f *fakeStore) ThreadAny(_ context.Context, id int64) (store.Thread, *time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t, ok := f.threads[id]
	if !ok {
		return t, nil, store.ErrNotFound
	}
	if at, gone := f.deleted[id]; gone {
		return t, &at, nil
	}
	return t, nil, nil
}

func (f *fakeStore) PurgeableThreads(_ context.Context, olderThan time.Duration, limit int) ([]int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ids []int64
	for id, at := range f.deleted {
		if time.Since(at) > olderThan && len(ids) < limit {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids, nil
}

func (f *fakeStore) PurgeThread(_ context.Context, id int64, olderThan time.Duration) (store.Thread, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	at, gone := f.deleted[id]
	if !gone || time.Since(at) <= olderThan {
		return store.Thread{}, store.ErrNotFound
	}
	t := f.threads[id]
	delete(f.threads, id)
	delete(f.deleted, id)
	return t, nil
}

func (f *fakeStore) CreateSession(_ context.Context, threadID int64, pod string, hash []byte) (store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sessions {
		if s.ThreadID == threadID && s.Live() {
			return store.Session{}, store.ErrSessionLive
		}
	}
	now := time.Now()
	s := store.Session{ID: int64(len(f.sessions) + 1), ThreadID: threadID, Pod: pod, State: store.SessionStarting, StartedAt: now, LastActive: now}
	f.sessions = append(f.sessions, s)
	f.hashes[s.ID] = hash
	return s, nil
}

func (f *fakeStore) LiveSession(_ context.Context, threadID int64) (store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sessions {
		if s.ThreadID == threadID && s.Live() {
			return s, nil
		}
	}
	return store.Session{}, store.ErrNotFound
}

func (f *fakeStore) StalledSessions(context.Context, time.Duration) ([]store.StalledSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []store.StalledSession
	for _, s := range f.sessions {
		if card, ok := f.stalled[s.ID]; ok && s.State == store.SessionRunning {
			out = append(out, store.StalledSession{ID: s.ID, CardOpen: card})
		}
	}
	return out, nil
}

func (f *fakeStore) LiveSessions(context.Context) ([]store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var live []store.Session
	for _, s := range f.sessions {
		if s.Live() {
			live = append(live, s)
		}
	}
	slices.SortStableFunc(live, func(a, b store.Session) int { return a.LastActive.Compare(b.LastActive) })
	return live, nil
}

func (f *fakeStore) SessionByTokenHash(_ context.Context, hash []byte) (store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, s := range f.sessions {
		if s.Live() && bytes.Equal(f.hashes[s.ID], hash) {
			return s, nil
		}
	}
	return store.Session{}, store.ErrNotFound
}

func (f *fakeStore) EndSession(_ context.Context, id int64, state, reason string) (store.Session, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s := &f.sessions[id-1]
	if !s.Live() {
		return store.Session{}, store.ErrSessionEnded
	}
	s.State, s.StoppedReason = state, reason
	delete(f.hashes, id)
	return *s, nil
}

func (f *fakeStore) RunningTurn(_ context.Context, threadID int64) (store.Turn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, t := range f.turns {
		if t.ThreadID == threadID && t.Status == store.TurnRunning {
			return t, nil
		}
	}
	return store.Turn{}, store.ErrNotFound
}

func (f *fakeStore) EndTurn(_ context.Context, id int64, status string, _ json.RawMessage, reason string) (store.Turn, store.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	t := &f.turns[id-1]
	t.Status, t.FailureReason = status, reason
	e := store.Event{ThreadID: t.ThreadID, Seq: int64(len(f.events) + 1), TurnID: &t.ID, Kind: store.EventTurnEnded}
	f.events = append(f.events, e)
	return *t, e, nil
}

func (f *fakeStore) AppendEvent(_ context.Context, threadID int64, _ *int64, kind string, payload json.RawMessage) (store.Event, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	e := store.Event{ThreadID: threadID, Seq: int64(len(f.events) + 1), Kind: kind, Payload: payload}
	f.events = append(f.events, e)
	return e, nil
}

func (f *fakeStore) Audit(_ context.Context, e store.AuditEvent) (store.AuditEvent, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.audit = append(f.audit, e)
	return e, nil
}

// setSession changes a session's state and activity, as the relay will.
func (f *fakeStore) setSession(id int64, state string, lastActive time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sessions[id-1].State = state
	f.sessions[id-1].LastActive = lastActive
}

func (f *fakeStore) auditKinds() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var kinds []string
	for _, e := range f.audit {
		kinds = append(kinds, e.Kind+":"+e.Decision)
	}
	return kinds
}

func testConfig() Config {
	return Config{
		Namespace:      "agent-hub",
		Image:          "ghcr.io/jcwearn/agent-hub-session:1.2.3@sha256:abc",
		ServiceAccount: "agent-hub-session",
		StorageClass:   "truenas-nfs-sandbox",
		WorkspaceSize:  resource.MustParse("10Gi"),
		ControllerURL:  "http://agent-hub.agent-hub.svc:8081",
		GitBotName:     "agent-hub[bot]",
		GitBotEmail:    "1+agent-hub[bot]@users.noreply.github.com",
		Cap:            2,
		Idle:           15 * time.Minute,
		StartTimeout:   5 * time.Minute,
		SilenceTimeout: 2 * time.Minute,
		StallTimeout:   time.Hour,
		Retention:      30 * 24 * time.Hour,
		PurgeAfter:     7 * 24 * time.Hour,
		Interval:       time.Minute,
	}
}

type harness struct {
	m    *Manager
	st   *fakeStore
	kube *fake.Clientset
	now  time.Time
}

func newHarness(t *testing.T, threadIDs ...int64) *harness {
	t.Helper()
	h := &harness{st: newFakeStore(threadIDs...), kube: fake.NewClientset(), now: time.Now()}
	h.m = New(testConfig(), h.st, h.kube, prometheus.NewRegistry())
	h.m.now = func() time.Time { return h.now }
	h.m.started = h.now
	return h
}

func (h *harness) pods(t *testing.T) []corev1.Pod {
	t.Helper()
	l, err := h.kube.CoreV1().Pods("agent-hub").List(t.Context(), metav1.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return l.Items
}

func (h *harness) setPodPhase(t *testing.T, name string, status corev1.PodStatus) {
	t.Helper()
	p, err := h.kube.CoreV1().Pods("agent-hub").Get(t.Context(), name, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	p.Status = status
	if _, err := h.kube.CoreV1().Pods("agent-hub").UpdateStatus(t.Context(), p, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestEnsureStartsOneSessionPerThread(t *testing.T) {
	h := newHarness(t, 1)
	ctx := t.Context()

	s, err := h.m.Ensure(ctx, 1, "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if s.State != store.SessionStarting || !strings.HasPrefix(s.Pod, "session-1-") {
		t.Errorf("session = %+v", s)
	}
	again, err := h.m.Ensure(ctx, 1, "me@example.com")
	if err != nil || again.ID != s.ID {
		t.Errorf("second Ensure = %+v, %v; want the same session", again, err)
	}
	if n := len(h.pods(t)); n != 1 {
		t.Errorf("%d pods, want 1", n)
	}
	if _, err := h.kube.CoreV1().PersistentVolumeClaims("agent-hub").Get(ctx, "thread-1", metav1.GetOptions{}); err != nil {
		t.Errorf("workspace PVC: %v", err)
	}
	sec, err := h.kube.CoreV1().Secrets("agent-hub").Get(ctx, s.Pod, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The Secret holds the token whose hash the store has, so the pod's token
	// authenticates as this session.
	if got, _ := h.st.SessionByTokenHash(ctx, HashToken(string(sec.Data[secretTokenKey]))); got.ID != s.ID {
		t.Error("the Secret's token does not match the stored hash")
	}
	if got := h.st.auditKinds(); !slices.Equal(got, []string{"workspace.create:", "session.start:"}) {
		t.Errorf("audit = %v", got)
	}
	if len(h.st.events) != 1 || h.st.events[0].Kind != EventSession {
		t.Errorf("events = %+v", h.st.events)
	}

	if _, err := h.m.Ensure(ctx, 99, "me@example.com"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("missing thread: err = %v, want ErrNotFound", err)
	}
}

func TestEnsureReusesTheWorkspace(t *testing.T) {
	h := newHarness(t, 1)
	ctx := t.Context()
	if _, err := h.m.Ensure(ctx, 1, "me"); err != nil {
		t.Fatal(err)
	}
	if err := h.m.Stop(ctx, 1, "me"); err != nil {
		t.Fatal(err)
	}
	s, err := h.m.Ensure(ctx, 1, "me")
	if err != nil {
		t.Fatal(err)
	}
	p, err := h.kube.CoreV1().Pods("agent-hub").Get(ctx, s.Pod, metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if claim := p.Spec.Volumes[0].PersistentVolumeClaim.ClaimName; claim != "thread-1" {
		t.Errorf("resumed session mounts %q", claim)
	}
	if n := strings.Count(strings.Join(h.st.auditKinds(), ","), "workspace.create"); n != 1 {
		t.Errorf("workspace created %d times, want once", n)
	}
}

func TestCapEvictsTheLongestIdleSession(t *testing.T) {
	h := newHarness(t, 1, 2, 3, 4)
	ctx := t.Context()
	a, _ := h.m.Ensure(ctx, 1, "me")
	b, _ := h.m.Ensure(ctx, 2, "me")

	// Both busy: no room.
	h.st.setSession(a.ID, store.SessionRunning, h.now.Add(-time.Hour))
	h.st.setSession(b.ID, store.SessionRunning, h.now)
	if _, err := h.m.Ensure(ctx, 3, "me"); !errors.Is(err, ErrBusy) {
		t.Fatalf("at the cap with every session busy: err = %v, want ErrBusy", err)
	}

	// b idle but a working: b goes, even though a was active longer ago.
	h.st.setSession(b.ID, store.SessionIdle, h.now.Add(-time.Minute))
	c, err := h.m.Ensure(ctx, 3, "me")
	if err != nil {
		t.Fatal(err)
	}
	if s := h.st.sessions[b.ID-1]; s.State != store.SessionStopped || !strings.Contains(s.StoppedReason, "thread 3") {
		t.Errorf("evicted session = %+v", s)
	}
	if s := h.st.sessions[a.ID-1]; !s.Live() {
		t.Error("the busy session was evicted")
	}
	names := map[string]bool{}
	for _, p := range h.pods(t) {
		names[p.Name] = true
	}
	if names[b.Pod] || !names[a.Pod] || !names[c.Pod] {
		t.Errorf("pods = %v", names)
	}
	if !slices.Contains(h.st.auditKinds(), "session.stop:evicted") {
		t.Errorf("no eviction in the audit log: %v", h.st.auditKinds())
	}
}

func TestStopRevokesAndInterruptsTheTurn(t *testing.T) {
	h := newHarness(t, 1)
	ctx := t.Context()
	s, _ := h.m.Ensure(ctx, 1, "me")
	sec, _ := h.kube.CoreV1().Secrets("agent-hub").Get(ctx, s.Pod, metav1.GetOptions{})
	token := string(sec.Data[secretTokenKey])
	h.st.turns = append(h.st.turns, store.Turn{ID: 1, ThreadID: 1, SessionID: s.ID, Status: store.TurnRunning})

	if err := h.m.Stop(ctx, 1, "me@example.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := h.st.SessionByTokenHash(ctx, HashToken(token)); !errors.Is(err, store.ErrNotFound) {
		t.Error("the token still works after Stop")
	}
	if got := h.st.turns[0]; got.Status != store.TurnInterrupted {
		t.Errorf("turn = %+v, want interrupted", got)
	}
	if len(h.pods(t)) != 0 {
		t.Error("pod not deleted")
	}
	if _, err := h.kube.CoreV1().Secrets("agent-hub").Get(ctx, s.Pod, metav1.GetOptions{}); err == nil {
		t.Error("Secret not deleted")
	}
	last := h.st.audit[len(h.st.audit)-1]
	if last.Actor != "me@example.com" || last.Kind != "session.stop" || last.Decision != outcomeManual {
		t.Errorf("audit = %+v", last)
	}
	if err := h.m.Stop(ctx, 1, "me"); err != nil {
		t.Errorf("Stop with no live session: %v", err)
	}
}

func TestReconcile(t *testing.T) {
	cases := []struct {
		name      string
		setup     func(t *testing.T, h *harness, s store.Session)
		wantState string
		wantIn    string
	}{
		{
			name:      "healthy",
			setup:     func(t *testing.T, h *harness, s store.Session) { h.st.setSession(s.ID, store.SessionIdle, h.now) },
			wantState: store.SessionIdle,
		},
		{
			name: "pod deleted",
			setup: func(t *testing.T, h *harness, s store.Session) {
				_ = h.kube.CoreV1().Pods("agent-hub").Delete(t.Context(), s.Pod, metav1.DeleteOptions{})
			},
			wantState: store.SessionCrashed,
			wantIn:    "disappeared",
		},
		{
			name: "OOM killed",
			setup: func(t *testing.T, h *harness, s store.Session) {
				h.setPodPhase(t, s.Pod, corev1.PodStatus{Phase: corev1.PodFailed, ContainerStatuses: []corev1.ContainerStatus{{
					State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: 137, Reason: "OOMKilled"}},
				}}})
			},
			wantState: store.SessionCrashed,
			wantIn:    "OOMKilled",
		},
		{
			name: "never connected",
			setup: func(t *testing.T, h *harness, s store.Session) {
				h.setPodPhase(t, s.Pod, corev1.PodStatus{Phase: corev1.PodPending, ContainerStatuses: []corev1.ContainerStatus{{
					State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff"}},
				}}})
				h.now = h.now.Add(6 * time.Minute)
			},
			wantState: store.SessionCrashed,
			wantIn:    "ImagePullBackOff",
		},
		{
			name: "gone silent",
			setup: func(t *testing.T, h *harness, s store.Session) {
				h.st.setSession(s.ID, store.SessionRunning, h.now)
				h.now = h.now.Add(3 * time.Minute)
			},
			wantState: store.SessionCrashed,
			wantIn:    "silent",
		},
		{
			name: "heard from recently",
			setup: func(t *testing.T, h *harness, s store.Session) {
				h.st.setSession(s.ID, store.SessionRunning, h.now)
				h.now = h.now.Add(3 * time.Minute)
				h.m.Heartbeat(s.ID)
			},
			wantState: store.SessionRunning,
		},
		{
			name: "idle too long",
			setup: func(t *testing.T, h *harness, s store.Session) {
				h.st.setSession(s.ID, store.SessionIdle, h.now)
				h.now = h.now.Add(16 * time.Minute)
				h.m.Heartbeat(s.ID)
			},
			wantState: store.SessionStopped,
			wantIn:    "idle",
		},
		{
			name: "waiting on a card too long",
			setup: func(t *testing.T, h *harness, s store.Session) {
				h.st.setSession(s.ID, store.SessionRunning, h.now)
				h.st.stalled = map[int64]bool{s.ID: true}
				h.m.Heartbeat(s.ID)
			},
			wantState: store.SessionStopped,
			wantIn:    "waited more than 1h0m0s on an unanswered card",
		},
		{
			name: "running with no activity too long",
			setup: func(t *testing.T, h *harness, s store.Session) {
				h.st.setSession(s.ID, store.SessionRunning, h.now)
				h.st.stalled = map[int64]bool{s.ID: false}
				h.m.Heartbeat(s.ID)
			},
			wantState: store.SessionStopped,
			wantIn:    "no activity for more than 1h0m0s",
		},
		{
			name: "running past the idle time",
			setup: func(t *testing.T, h *harness, s store.Session) {
				h.st.setSession(s.ID, store.SessionRunning, h.now)
				h.now = h.now.Add(time.Hour)
				h.m.Heartbeat(s.ID)
			},
			wantState: store.SessionRunning,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, 1)
			s, err := h.m.Ensure(t.Context(), 1, "me")
			if err != nil {
				t.Fatal(err)
			}
			h.st.turns = append(h.st.turns, store.Turn{ID: 1, ThreadID: 1, SessionID: s.ID, Status: store.TurnRunning})
			tc.setup(t, h, s)
			if err := h.m.Reconcile(t.Context()); err != nil {
				t.Fatal(err)
			}
			got := h.st.sessions[s.ID-1]
			if got.State != tc.wantState || !strings.Contains(got.StoppedReason, tc.wantIn) {
				t.Errorf("session = %s %q, want %s containing %q", got.State, got.StoppedReason, tc.wantState, tc.wantIn)
			}
			if got.Live() != (len(h.pods(t)) == 1) {
				t.Errorf("live = %v but %d pods", got.Live(), len(h.pods(t)))
			}
			if got.State == store.SessionCrashed {
				if turn := h.st.turns[0]; turn.Status != store.TurnFailed || turn.FailureReason != got.StoppedReason {
					t.Errorf("turn after a crash = %+v", turn)
				}
				if !slices.Contains(h.st.auditKinds(), "session.crash:crashed") {
					t.Errorf("audit = %v", h.st.auditKinds())
				}
			}
		})
	}
}

func TestReconcileDeletesOrphans(t *testing.T) {
	h := newHarness(t, 1)
	ctx := t.Context()
	l := map[string]string{LabelApp: AppValue, LabelThread: "7"}
	_, _ = h.kube.CoreV1().Pods("agent-hub").Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "session-7-aaaaaa", Labels: l}}, metav1.CreateOptions{})
	_, _ = h.kube.CoreV1().Secrets("agent-hub").Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "session-7-aaaaaa", Labels: l}}, metav1.CreateOptions{})
	// Not ours: no session label.
	_, _ = h.kube.CoreV1().Pods("agent-hub").Create(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "agent-hub-abc"}}, metav1.CreateOptions{})
	s, _ := h.m.Ensure(ctx, 1, "me")
	h.st.setSession(s.ID, store.SessionIdle, h.now)

	if err := h.m.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, p := range h.pods(t) {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"agent-hub-abc", s.Pod}) {
		t.Errorf("pods after reconcile = %v", names)
	}
	if _, err := h.kube.CoreV1().Secrets("agent-hub").Get(ctx, "session-7-aaaaaa", metav1.GetOptions{}); err == nil {
		t.Error("orphan Secret kept")
	}
}

func TestWorkspaceGC(t *testing.T) {
	h := newHarness(t, 1, 2, 3, 5)
	ctx := t.Context()
	for _, id := range []int64{1, 2, 3, 4, 5} {
		_, _ = h.kube.CoreV1().PersistentVolumeClaims("agent-hub").Create(ctx, buildPVC(h.m.cfg, id), metav1.CreateOptions{})
	}
	old := h.now.Add(-31 * 24 * time.Hour)
	h.st.threads[1] = store.Thread{ID: 1, UpdatedAt: old} // stale: deleted
	h.st.threads[2] = store.Thread{ID: 2, UpdatedAt: h.now}
	h.st.threads[3] = store.Thread{ID: 3, UpdatedAt: old} // stale but has a live session: kept
	// Thread 4 does not exist: deleted.
	h.st.threads[5] = store.Thread{ID: 5, UpdatedAt: old} // stale but deleted and restorable: kept until purged
	h.st.deleted[5] = time.Now()
	s, _ := h.m.Ensure(ctx, 3, "me")
	h.st.setSession(s.ID, store.SessionIdle, h.now)

	if err := h.m.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	l, _ := h.kube.CoreV1().PersistentVolumeClaims("agent-hub").List(ctx, metav1.ListOptions{})
	var names []string
	for _, p := range l.Items {
		names = append(names, p.Name)
	}
	slices.Sort(names)
	if !slices.Equal(names, []string{"thread-2", "thread-3", "thread-5"}) {
		t.Errorf("workspaces after GC = %v", names)
	}
	if n := strings.Count(strings.Join(h.st.auditKinds(), ","), "workspace.delete"); n != 2 {
		t.Errorf("%d workspace.delete audit rows, want 2", n)
	}

	// GC runs at most hourly.
	_, _ = h.kube.CoreV1().PersistentVolumeClaims("agent-hub").Create(ctx, buildPVC(h.m.cfg, 1), metav1.CreateOptions{})
	if err := h.m.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := h.kube.CoreV1().PersistentVolumeClaims("agent-hub").Get(ctx, "thread-1", metav1.GetOptions{}); err != nil {
		t.Error("GC ran again within the hour")
	}
}

func TestAuthenticate(t *testing.T) {
	h := newHarness(t, 1)
	ctx := t.Context()
	s, _ := h.m.Ensure(ctx, 1, "me")
	sec, _ := h.kube.CoreV1().Secrets("agent-hub").Get(ctx, s.Pod, metav1.GetOptions{})
	token := string(sec.Data[secretTokenKey])

	var beats []int64
	handler := Authenticate(h.st, func(id int64) { beats = append(beats, id) }, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := SessionFrom(r.Context())
		if !ok || got.ID != s.ID {
			t.Errorf("session in context = %+v, %v", got, ok)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	call := func(auth string) int {
		r := httptest.NewRequest(http.MethodGet, "/session/ws", http.NoBody)
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w.Code
	}

	if code := call("Bearer " + token); code != http.StatusNoContent {
		t.Errorf("live token: %d", code)
	}
	if !slices.Equal(beats, []int64{s.ID}) {
		t.Errorf("heartbeats = %v", beats)
	}
	for _, auth := range []string{"", "Bearer ", "Basic " + token, "Bearer wrong"} {
		if code := call(auth); code != http.StatusUnauthorized {
			t.Errorf("Authorization %q: %d, want 401", auth, code)
		}
	}
	if err := h.m.Stop(ctx, 1, "me"); err != nil {
		t.Fatal(err)
	}
	if code := call("Bearer " + token); code != http.StatusUnauthorized {
		t.Errorf("token of a stopped session: %d, want 401", code)
	}
}

func TestConfigURLs(t *testing.T) {
	c := testConfig()
	if got := c.relayURL(); got != "ws://agent-hub.agent-hub.svc:8081/session/ws" {
		t.Errorf("relayURL = %s", got)
	}
	if got := c.proxyURL(); got != "http://agent-hub.agent-hub.svc:8081/anthropic" {
		t.Errorf("proxyURL = %s", got)
	}
	c.ControllerURL = "https://hub.example/"
	if got := c.relayURL(); got != "wss://hub.example/session/ws" {
		t.Errorf("https relayURL = %s", got)
	}
	if err := testConfig().Validate(); err != nil {
		t.Errorf("Validate: %v", err)
	}
	bad := testConfig()
	bad.ControllerURL = "agent-hub:8081"
	if err := bad.Validate(); err == nil {
		t.Error("a URL with no scheme validated")
	}
}

func TestPurgeDeletedThreads(t *testing.T) {
	h := newHarness(t, 1, 2, 3)
	ctx := t.Context()
	h.st.deleted[1] = time.Now().Add(-8 * 24 * time.Hour) // past PurgeAfter: purged
	h.st.deleted[2] = time.Now().Add(-time.Hour)          // restorable still: kept
	_, _ = h.kube.CoreV1().PersistentVolumeClaims("agent-hub").Create(ctx, buildPVC(h.m.cfg, 1), metav1.CreateOptions{})

	if err := h.m.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.st.ThreadAny(ctx, 1); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("thread 1 not purged: %v", err)
	}
	for _, id := range []int64{2, 3} {
		if _, _, err := h.st.ThreadAny(ctx, id); err != nil {
			t.Errorf("thread %d purged: %v", id, err)
		}
	}
	kinds := strings.Join(h.st.auditKinds(), ",")
	if strings.Count(kinds, "thread.purge") != 1 {
		t.Errorf("audit = %s, want one thread.purge", kinds)
	}
	// The workspace pass in the same reconcile finds the thread gone.
	if _, err := h.kube.CoreV1().PersistentVolumeClaims("agent-hub").Get(ctx, "thread-1", metav1.GetOptions{}); err == nil {
		t.Error("the purged thread's workspace was kept")
	}

	// Purging runs at most hourly.
	h.st.deleted[2] = time.Now().Add(-8 * 24 * time.Hour)
	if err := h.m.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.st.ThreadAny(ctx, 2); err != nil {
		t.Error("purged again within the hour")
	}
	h.now = h.now.Add(time.Hour)
	if err := h.m.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if _, _, err := h.st.ThreadAny(ctx, 2); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("thread 2 not purged an hour later: %v", err)
	}
}
