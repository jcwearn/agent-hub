package ratelimit

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
)

type tokens map[string]store.Session

func (t tokens) SessionByTokenHash(_ context.Context, hash []byte) (store.Session, error) {
	for tok, s := range t {
		if bytes.Equal(sessions.HashToken(tok), hash) {
			return s, nil
		}
	}
	return store.Session{}, store.ErrNotFound
}

type auditor struct {
	mu     sync.Mutex
	events []store.AuditEvent
}

func (a *auditor) Audit(_ context.Context, e store.AuditEvent) (store.AuditEvent, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, e)
	return e, nil
}

func (a *auditor) all() []store.AuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]store.AuditEvent(nil), a.events...)
}

type rig struct {
	lim     *Limiter
	audit   *auditor
	metric  *prometheus.CounterVec
	now     time.Time
	handler http.Handler
	// release, when set, holds each request until it is closed.
	release chan struct{}
	started chan struct{}
}

func newRig(t *testing.T, cfg Config) *rig {
	t.Helper()
	if cfg.ErrorBody == nil {
		cfg.ErrorBody = func(m string) []byte { b, _ := json.Marshal(map[string]string{"message": m}); return b }
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	r := &rig{audit: &auditor{}, metric: NewMetric(prometheus.NewRegistry()), now: time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)}
	r.lim = New(cfg, r.audit, r.metric)
	r.lim.Now = func() time.Time { return r.now }
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if r.release != nil {
			r.started <- struct{}{}
			<-r.release
		}
		w.WriteHeader(http.StatusOK)
	})
	r.handler = sessions.Authenticate(tokens{
		"a": {ID: 1, ThreadID: 10},
		"b": {ID: 2, ThreadID: 20},
	}, func(int64) {}, r.lim.Wrap(inner))
	return r
}

func (r *rig) call(token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/v1/messages", http.NoBody)
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	r.handler.ServeHTTP(w, req)
	return w
}

func codes(r *rig, token string, n int) string {
	var out []string
	for range n {
		out = append(out, fmt.Sprint(r.call(token).Code))
	}
	return strings.Join(out, " ")
}

func TestBurstThenRefill(t *testing.T) {
	r := newRig(t, Config{Name: "anthropic", PerMinute: 60, Burst: 3})
	if got := codes(r, "a", 4); got != "200 200 200 429" {
		t.Fatalf("burst = %s", got)
	}
	w := r.call("a")
	if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") != "1" {
		t.Errorf("429 = %d, Retry-After %q", w.Code, w.Header().Get("Retry-After"))
	}
	var body struct{ Message string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || !strings.Contains(body.Message, "anthropic rate limit") {
		t.Errorf("body = %s", w.Body)
	}

	r.now = r.now.Add(2 * time.Second) // 1/s refills two
	if got := codes(r, "a", 3); got != "200 200 429" {
		t.Errorf("after 2s = %s", got)
	}
	r.now = r.now.Add(time.Hour) // never past the burst
	if got := codes(r, "a", 4); got != "200 200 200 429" {
		t.Errorf("after an hour = %s", got)
	}
}

func TestRetryAfterIsTheWaitForOneToken(t *testing.T) {
	r := newRig(t, Config{Name: "github", PerMinute: 6, Burst: 1}) // one per 10s
	r.call("a")
	r.now = r.now.Add(3 * time.Second)
	if got := r.call("a").Header().Get("Retry-After"); got != "7" {
		t.Errorf("Retry-After = %q, want 7", got)
	}
}

func TestSessionsAreIsolated(t *testing.T) {
	r := newRig(t, Config{Name: "anthropic", PerMinute: 60, Burst: 2})
	if got := codes(r, "a", 3); got != "200 200 429" {
		t.Fatalf("a = %s", got)
	}
	if got := codes(r, "b", 2); got != "200 200" {
		t.Errorf("b = %s, want untouched by a", got)
	}
	if got := r.call("nobody").Code; got != http.StatusUnauthorized {
		t.Errorf("no session = %d", got)
	}
}

func TestConcurrencyCapReleasesWhenTheResponseEnds(t *testing.T) {
	r := newRig(t, Config{Name: "anthropic", PerMinute: 6000, Burst: 100, Concurrency: 2})
	r.release, r.started = make(chan struct{}), make(chan struct{}, 3)
	done := make(chan int, 3)
	for range 2 {
		go func() { done <- r.call("a").Code }()
		<-r.started
	}
	w := r.call("a")
	if w.Code != http.StatusTooManyRequests || !strings.Contains(w.Body.String(), "concurrency") {
		t.Fatalf("third in flight = %d %s", w.Code, w.Body)
	}
	// Another session is not held back by a's streams.
	go func() { done <- r.call("b").Code }()
	<-r.started
	close(r.release)
	for range 3 {
		if c := <-done; c != http.StatusOK {
			t.Errorf("held request = %d", c)
		}
	}
	r.release = nil
	if got := codes(r, "a", 2); got != "200 200" {
		t.Errorf("after the streams ended = %s", got)
	}
}

func TestOneAuditRowPerEpisode(t *testing.T) {
	r := newRig(t, Config{Name: "github", PerMinute: 60, Burst: 1})
	codes(r, "a", 5) // one admitted, four refused: one episode
	r.now = r.now.Add(time.Second)
	codes(r, "a", 3) // admitted again, then a second episode
	ev := r.audit.all()
	if len(ev) != 2 {
		t.Fatalf("%d audit rows, want 2: %+v", len(ev), ev)
	}
	e := ev[0]
	if e.Actor != "session:1" || *e.ThreadID != 10 || e.Kind != "rate_limited" || e.Target != "github" || e.Decision != "deny" {
		t.Errorf("audit row = %+v", e)
	}
	var p struct {
		Reason string
		Burst  int
	}
	if err := json.Unmarshal(e.Payload, &p); err != nil || p.Reason != "rate" || p.Burst != 1 {
		t.Errorf("payload = %s", e.Payload)
	}
	if got := testutil.ToFloat64(r.metric.WithLabelValues("github", "rate")); got != 6 {
		t.Errorf("metric = %v, want 6 refusals", got)
	}
}

func TestIdleSessionsAreForgotten(t *testing.T) {
	r := newRig(t, Config{Name: "anthropic", PerMinute: 60, Burst: 1})
	r.call("a")
	r.call("b")
	r.now = r.now.Add(idleAfter + 2*time.Minute)
	r.call("b")
	r.lim.mu.Lock()
	_, a := r.lim.sessions[1]
	_, b := r.lim.sessions[2]
	r.lim.mu.Unlock()
	if a || !b {
		t.Errorf("after the sweep: a kept = %v, b kept = %v", a, b)
	}
}

func TestValidate(t *testing.T) {
	for _, c := range []Config{
		{Name: "x", PerMinute: 0, Burst: 1},
		{Name: "x", PerMinute: 1, Burst: 0},
		{Name: "x", PerMinute: 1, Burst: 1, Concurrency: -1},
	} {
		if c.Validate() == nil {
			t.Errorf("%+v is valid", c)
		}
	}
}
