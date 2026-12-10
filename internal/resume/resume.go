// Package resume continues a thread whose turn stopped on a usage limit,
// once the limit has reset.
package resume

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jcwearn/agent-hub/internal/relay"
	"github.com/jcwearn/agent-hub/internal/store"
)

// Text is the message that resumes a thread. It is fixed: nothing in it
// comes from the agent or the API.
const Text = "The usage limit has reset. Continue where you left off; check the last tool call's result before repeating it."

// Actor sends the resume messages and appears in the audit log.
const Actor = "agent-hub"

const (
	// MaxAttempts is how many limits in a row are resumed before giving up.
	MaxAttempts = 8
	// afterReset is how long after the reset time a resume waits.
	afterReset = time.Minute
	// busyRetry is how long a resume waits when no session can start.
	busyRetry = 5 * time.Minute
	// every is how often due resumes are looked for.
	every = 30 * time.Second
)

// backoff is the wait for an unknown reset time, by attempt.
var backoff = []time.Duration{5 * time.Minute, 15 * time.Minute, 30 * time.Minute, time.Hour}

// Store is what resuming needs from the database.
type Store interface {
	ScheduleResume(ctx context.Context, threadID int64, maxAttempts int, at func(int) (time.Time, bool)) (store.Event, error)
	RescheduleResume(ctx context.Context, threadID int64, at time.Time) (store.Event, error)
	ClaimResume(ctx context.Context, threadID int64) error
	DueResumes(ctx context.Context, now time.Time) ([]int64, error)
	CancelResume(ctx context.Context, threadID int64) (*store.Event, error)
	ResetResumeAttempts(ctx context.Context, threadID int64) error
	CreateMessage(ctx context.Context, threadID int64, clientID, text, createdBy string, attachments []int64) (store.Message, *store.Event, error)
	Audit(ctx context.Context, e store.AuditEvent) (store.AuditEvent, error)
}

// Sessions starts a thread's session.
type Sessions interface {
	Ensure(ctx context.Context, threadID int64, actor string) (store.Session, error)
}

// Agents delivers a message to a thread's agent-host.
type Agents interface {
	SendUser(ctx context.Context, threadID int64, m store.Message) error
}

// Resumer schedules and runs resumes.
type Resumer struct {
	Store    Store
	Sessions Sessions
	Agents   Agents
	Publish  func(store.Event)
	// LimitedUntil is when the account's limit resets, zero if unknown.
	LimitedUntil func() time.Time
	// Now is the clock; tests replace it.
	Now func() time.Time
}

func (r *Resumer) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

// TurnEnded is the relay's OnTurnEnd: a turn that failed on a usage limit
// schedules a resume, and one that completed starts the count again.
func (r *Resumer) TurnEnded(threadID int64, status, apiError string) {
	ctx := context.Background()
	switch {
	case status == store.TurnFailed && apiError == "rate_limit_error":
		r.limited(ctx, threadID)
	case status == store.TurnCompleted:
		if err := r.Store.ResetResumeAttempts(ctx, threadID); err != nil {
			slog.Warn("resume: reset attempts", "thread", threadID, "err", err)
		}
	}
}

func (r *Resumer) limited(ctx context.Context, threadID int64) {
	ev, err := r.Store.ScheduleResume(ctx, threadID, MaxAttempts, func(attempt int) (time.Time, bool) {
		if until := r.LimitedUntil(); !until.IsZero() {
			return until.Add(afterReset), true
		}
		return r.now().Add(backoff[min(attempt, len(backoff))-1]), false
	})
	if err != nil {
		slog.Error("resume: schedule", "thread", threadID, "err", err)
		return
	}
	r.Publish(ev)
	r.audit(ctx, threadID, ev.Kind, ev.Payload)
}

// Cancel drops the thread's pending resume, if it has one.
func (r *Resumer) Cancel(ctx context.Context, threadID int64, by string) error {
	ev, err := r.Store.CancelResume(ctx, threadID)
	if err != nil || ev == nil {
		return err
	}
	r.Publish(*ev)
	r.auditBy(ctx, threadID, by, ev.Kind, nil)
	return nil
}

// ResumeNow runs the thread's pending resume at once. It returns
// store.ErrNotFound when none is pending.
func (r *Resumer) ResumeNow(ctx context.Context, threadID int64) error {
	if err := r.Store.ClaimResume(ctx, threadID); err != nil {
		return err
	}
	r.run(ctx, threadID)
	return nil
}

// Run resumes due threads every 30 seconds until ctx ends.
func (r *Resumer) Run(ctx context.Context) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		r.tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// tick resumes the threads that are due.
func (r *Resumer) tick(ctx context.Context) {
	ids, err := r.Store.DueResumes(ctx, r.now())
	if err != nil && ctx.Err() == nil {
		slog.Error("resume: due threads", "err", err)
	}
	for _, id := range ids {
		if err := r.Store.ClaimResume(ctx, id); err != nil {
			continue // cancelled or taken since
		}
		r.run(ctx, id)
	}
}

// run sends the resume message to a claimed thread. When no session can
// start, it tries again later instead.
func (r *Resumer) run(ctx context.Context, threadID int64) {
	if _, err := r.Sessions.Ensure(ctx, threadID, Actor); err != nil {
		slog.Warn("resume: start session", "thread", threadID, "err", err)
		ev, rerr := r.Store.RescheduleResume(ctx, threadID, r.now().Add(busyRetry))
		if rerr != nil {
			slog.Error("resume: reschedule", "thread", threadID, "err", rerr)
			return
		}
		r.Publish(ev)
		return
	}
	msg, ev, err := r.Store.CreateMessage(ctx, threadID, newClientID(), Text, Actor, nil)
	if err != nil {
		slog.Error("resume: message", "thread", threadID, "err", err)
		return
	}
	if ev != nil {
		r.Publish(*ev)
	}
	r.audit(ctx, threadID, "resumed", nil)
	if err := r.Agents.SendUser(ctx, threadID, msg); err != nil && !errors.Is(err, relay.ErrNotConnected) {
		slog.Warn("resume: send", "thread", threadID, "err", err)
	}
}

func (r *Resumer) audit(ctx context.Context, threadID int64, decision string, payload json.RawMessage) {
	r.auditBy(ctx, threadID, Actor, decision, payload)
}

func (r *Resumer) auditBy(ctx context.Context, threadID int64, actor, decision string, payload json.RawMessage) {
	if payload == nil {
		payload = json.RawMessage(`{}`)
	}
	if _, err := r.Store.Audit(ctx, store.AuditEvent{
		Actor: actor, ThreadID: &threadID, Kind: "resume", Target: fmt.Sprintf("thread:%d", threadID),
		Decision: decision, Payload: payload,
	}); err != nil {
		slog.Error("resume: audit", "thread", threadID, "err", err)
	}
}

// newClientID is a random version 4 UUID, the message's idempotency key.
func newClientID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
