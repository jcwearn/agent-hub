// Package ratelimit caps each session's use of a proxy: a token bucket for
// the request rate, and optionally a cap on requests in flight. Sessions share
// the controller's upstream quotas (the Claude subscription, the GitHub App's
// 5000 requests an hour), so one runaway agent must not starve the others.
package ratelimit

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/jcwearn/agent-hub/internal/sessions"
	"github.com/jcwearn/agent-hub/internal/store"
)

// Config is one proxy's limits, the same for every session.
type Config struct {
	// Name is the proxy, in metrics and the audit log: anthropic or github.
	Name string
	// PerMinute is the sustained request rate.
	PerMinute float64
	// Burst is how many requests a quiet session may send at once.
	Burst int
	// Concurrency caps requests in flight; 0 means no cap. A request counts
	// until its response has been streamed.
	Concurrency int
	// ErrorBody is the 429's JSON body, in the shape the proxy's clients read.
	ErrorBody func(message string) []byte
}

// Auditor records the start of each episode of limiting.
type Auditor interface {
	Audit(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error)
}

// idleAfter is how long a session's state is kept once it is back at full
// burst with nothing in flight.
const idleAfter = 10 * time.Minute

// Limiter applies one Config to every session.
type Limiter struct {
	cfg     Config
	audit   Auditor
	limited *prometheus.CounterVec
	// Now is the clock; tests replace it.
	Now func() time.Time

	mu        sync.Mutex
	sessions  map[int64]*bucket
	lastSweep time.Time
}

type bucket struct {
	tokens   float64
	last     time.Time
	inFlight int
	// limited is set from a refusal until the next admitted request, so a
	// session hammering the limit writes one audit row, not one per request.
	limited bool
}

// New returns a Limiter. Several share one metric, from NewMetric.
func New(cfg Config, audit Auditor, limited *prometheus.CounterVec) *Limiter {
	return &Limiter{cfg: cfg, audit: audit, limited: limited, Now: time.Now, sessions: map[int64]*bucket{}}
}

// NewMetric is the counter every Limiter on a registry shares.
func NewMetric(reg prometheus.Registerer) *prometheus.CounterVec {
	c := prometheus.NewCounterVec(prometheus.CounterOpts{
		Name: "agent_hub_rate_limited_total",
		Help: "Requests refused by a per-session rate limit, by proxy and reason (rate or concurrency).",
	}, []string{"proxy", "reason"})
	reg.MustRegister(c)
	return c
}

// Validate reports the first problem with c.
func (c Config) Validate() error {
	switch {
	case c.PerMinute <= 0 || math.IsInf(c.PerMinute, 0) || math.IsNaN(c.PerMinute):
		return fmt.Errorf("%s: the rate must be a positive number per minute", c.Name)
	case c.Burst < 1:
		return fmt.Errorf("%s: the burst must be at least 1", c.Name)
	case c.Concurrency < 0:
		return fmt.Errorf("%s: the concurrency cap cannot be negative", c.Name)
	}
	return nil
}

// Wrap limits h. It must sit behind sessions.Authenticate.
func (l *Limiter) Wrap(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sess, ok := sessions.SessionFrom(r.Context())
		if !ok {
			http.Error(w, "no session", http.StatusUnauthorized)
			return
		}
		retry, reason, first := l.take(sess.ID)
		if reason != "" {
			l.refuse(w, r, sess, retry, reason, first)
			return
		}
		defer l.release(sess.ID)
		h.ServeHTTP(w, r)
	})
}

// take admits a request, or says why not, how long to wait, and whether this
// refusal starts an episode.
func (l *Limiter) take(id int64) (retry time.Duration, reason string, first bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.Now()
	l.sweep(now)
	b := l.sessions[id]
	if b == nil {
		b = &bucket{tokens: float64(l.cfg.Burst), last: now}
		l.sessions[id] = b
	}
	perSec := l.cfg.PerMinute / 60
	b.tokens = math.Min(float64(l.cfg.Burst), b.tokens+now.Sub(b.last).Seconds()*perSec)
	b.last = now
	switch {
	case l.cfg.Concurrency > 0 && b.inFlight >= l.cfg.Concurrency:
		reason, retry = "concurrency", time.Second
	case b.tokens < 1:
		reason, retry = "rate", time.Duration((1-b.tokens)/perSec*float64(time.Second))
	default:
		b.tokens--
		b.inFlight++
		b.limited = false
		return 0, "", false
	}
	first = !b.limited
	b.limited = true
	return retry, reason, first
}

func (l *Limiter) release(id int64) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if b := l.sessions[id]; b != nil {
		b.inFlight--
	}
}

// sweep drops sessions that are idle and back at full burst, at most once a
// minute. Must hold mu.
func (l *Limiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	for id, b := range l.sessions {
		if b.inFlight == 0 && now.Sub(b.last) > idleAfter {
			delete(l.sessions, id)
		}
	}
}

func (l *Limiter) refuse(w http.ResponseWriter, r *http.Request, sess store.Session, retry time.Duration, reason string, first bool) {
	l.limited.WithLabelValues(l.cfg.Name, reason).Inc()
	secs := max(1, int(math.Ceil(retry.Seconds())))
	msg := fmt.Sprintf("agent-hub: this session is over its %s %s limit; retry in %ds", l.cfg.Name, reason, secs)
	if first {
		slog.Warn("rate limited", "proxy", l.cfg.Name, "reason", reason, "thread", sess.ThreadID, "session", sess.ID)
		payload, _ := json.Marshal(map[string]any{
			"session": sess.ID, "reason": reason, "perMinute": l.cfg.PerMinute, "burst": l.cfg.Burst, "concurrency": l.cfg.Concurrency,
		})
		thread := sess.ThreadID
		if _, err := l.audit.Audit(r.Context(), store.AuditEvent{
			Actor: fmt.Sprintf("session:%d", sess.ID), ThreadID: &thread, Kind: "rate_limited",
			Target: l.cfg.Name, Decision: "deny", Payload: payload,
		}); err != nil {
			slog.Error("rate limited: audit failed", "proxy", l.cfg.Name, "thread", sess.ThreadID, "err", err)
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	w.WriteHeader(http.StatusTooManyRequests)
	_, _ = w.Write(l.cfg.ErrorBody(msg))
}
