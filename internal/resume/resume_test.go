package resume

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
	"github.com/jcwearn/agent-hub/internal/store/storetest"
)

func TestMain(m *testing.M) {
	os.Exit(storetest.Main(m))
}

type fakeSessions struct{ err error }

func (f *fakeSessions) Ensure(context.Context, int64, string) (store.Session, error) {
	return store.Session{}, f.err
}

type fakeAgents struct {
	mu   sync.Mutex
	sent []store.Message
}

func (f *fakeAgents) SendUser(_ context.Context, _ int64, m store.Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, m)
	return nil
}

type rig struct {
	r      *Resumer
	st     *store.Store
	agents *fakeAgents
	sess   *fakeSessions
	events []store.Event
	now    time.Time
	until  time.Time
	thread int64
}

func newRig(t *testing.T) *rig {
	st := storetest.Open(t)
	th, err := st.CreateThread(t.Context(), "t", "me")
	if err != nil {
		t.Fatal(err)
	}
	g := &rig{st: st, agents: &fakeAgents{}, sess: &fakeSessions{}, now: time.Now().Truncate(time.Second), thread: th.ID}
	g.r = &Resumer{Store: st, Sessions: g.sess, Agents: g.agents,
		Publish:      func(e store.Event) { g.events = append(g.events, e) },
		LimitedUntil: func() time.Time { return g.until },
		Now:          func() time.Time { return g.now }}
	return g
}

func (g *rig) last(t *testing.T) (string, store.ResumePlan) {
	t.Helper()
	if len(g.events) == 0 {
		t.Fatal("no events")
	}
	e := g.events[len(g.events)-1]
	var p store.ResumePlan
	_ = json.Unmarshal(e.Payload, &p)
	return e.Kind, p
}

func TestKnownResetAndBackoff(t *testing.T) {
	g := newRig(t)
	g.until = g.now.Add(2 * time.Hour)
	g.r.TurnEnded(g.thread, store.TurnFailed, "rate_limit_error")
	if k, p := g.last(t); k != store.EventResumeScheduled || !p.Known || !p.At.Equal(g.until.Add(time.Minute)) {
		t.Errorf("known: %s %+v", k, p)
	}
	// Other failures and interruptions schedule nothing.
	n := len(g.events)
	g.r.TurnEnded(g.thread, store.TurnFailed, "overloaded_error")
	g.r.TurnEnded(g.thread, store.TurnInterrupted, "rate_limit_error")
	if len(g.events) != n {
		t.Errorf("unrelated ends scheduled: %d events", len(g.events)-n)
	}

	g.until = time.Time{}
	want := []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, time.Hour}
	for i, d := range want {
		_ = g.st.ClaimResume(t.Context(), g.thread)
		g.r.TurnEnded(g.thread, store.TurnFailed, "rate_limit_error")
		if _, p := g.last(t); p.Known || p.Attempt != i+2 || !p.At.Equal(g.now.Add(d)) {
			t.Errorf("attempt %d: %+v, want %v", i+2, p, d)
		}
	}
	for range MaxAttempts - 5 {
		_ = g.st.ClaimResume(t.Context(), g.thread)
		g.r.TurnEnded(g.thread, store.TurnFailed, "rate_limit_error")
	}
	if k, p := g.last(t); k != store.EventResumeScheduled || p.Attempt != MaxAttempts {
		t.Errorf("attempt %d: %s %+v", MaxAttempts, k, p)
	}
	_ = g.st.ClaimResume(t.Context(), g.thread)
	g.r.TurnEnded(g.thread, store.TurnFailed, "rate_limit_error")
	if k, _ := g.last(t); k != store.EventResumeGaveUp {
		t.Errorf("after %d attempts: %s", MaxAttempts, k)
	}
}

func TestRunDueAndBusy(t *testing.T) {
	g := newRig(t)
	ctx := t.Context()
	g.r.TurnEnded(g.thread, store.TurnFailed, "rate_limit_error")

	// Not due yet.
	g.runOnce(t)
	if len(g.agents.sent) != 0 {
		t.Fatalf("sent early: %v", g.agents.sent)
	}

	// Due, but no session can start: tried again in five minutes.
	g.now = g.now.Add(5 * time.Minute)
	g.sess.err = sessions.ErrBusy
	g.runOnce(t)
	if k, p := g.last(t); k != store.EventResumeScheduled || p.Attempt != 1 || !p.At.Equal(g.now.Add(busyRetry)) {
		t.Errorf("busy: %s %+v", k, p)
	}

	// Due and free: the message goes out once.
	g.now = g.now.Add(busyRetry)
	g.sess.err = nil
	g.runOnce(t)
	g.runOnce(t)
	if len(g.agents.sent) != 1 || g.agents.sent[0].Text != Text {
		t.Fatalf("sent = %+v", g.agents.sent)
	}
	if k, _ := g.last(t); k != store.EventUserMessage {
		t.Errorf("last event = %s", k)
	}

	// A completed turn resets the count.
	g.r.TurnEnded(g.thread, store.TurnCompleted, "")
	g.r.TurnEnded(g.thread, store.TurnFailed, "rate_limit_error")
	if _, p := g.last(t); p.Attempt != 1 {
		t.Errorf("after a completed turn: attempt %d", p.Attempt)
	}
	if err := g.r.Cancel(ctx, g.thread, "me"); err != nil {
		t.Fatal(err)
	}
	if k, _ := g.last(t); k != store.EventResumeCancelled {
		t.Errorf("cancel: %s", k)
	}
}

// runOnce runs one pass of Run's loop.
func (g *rig) runOnce(t *testing.T) {
	t.Helper()
	g.r.tick(t.Context())
}
