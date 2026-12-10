package store

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
)

func TestResume(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th, err := s.CreateThread(ctx, "t", "me@example.com")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().Truncate(time.Second)
	at := func(attempt int) (time.Time, bool) {
		return now.Add(time.Duration(attempt) * time.Minute), attempt == 1
	}

	ev, err := s.ScheduleResume(ctx, th.ID, 2, at)
	if err != nil {
		t.Fatal(err)
	}
	var p ResumePlan
	if err := json.Unmarshal(ev.Payload, &p); err != nil || ev.Kind != EventResumeScheduled || p.Attempt != 1 || !p.Known || !p.At.Equal(now.Add(time.Minute)) {
		t.Fatalf("first = %s %s (%v)", ev.Kind, ev.Payload, err)
	}
	if due, _ := s.DueResumes(ctx, now); len(due) != 0 {
		t.Errorf("due early: %v", due)
	}
	if due, _ := s.DueResumes(ctx, now.Add(time.Minute)); len(due) != 1 || due[0] != th.ID {
		t.Errorf("due = %v", due)
	}

	// Claimed once only.
	if err := s.ClaimResume(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.ClaimResume(ctx, th.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second claim: %v", err)
	}
	// Busy: moved without counting an attempt.
	ev, err = s.RescheduleResume(ctx, th.ID, now.Add(5*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	_ = json.Unmarshal(ev.Payload, &p)
	if p.Attempt != 1 {
		t.Errorf("reschedule attempt = %d", p.Attempt)
	}
	_ = s.ClaimResume(ctx, th.ID)

	// A second limit in a row, then a third past the cap gives up.
	if ev, _ = s.ScheduleResume(ctx, th.ID, 2, at); json.Unmarshal(ev.Payload, &p) != nil || p.Attempt != 2 {
		t.Errorf("second = %s", ev.Payload)
	}
	_ = s.ClaimResume(ctx, th.ID)
	if ev, _ = s.ScheduleResume(ctx, th.ID, 2, at); ev.Kind != EventResumeGaveUp {
		t.Errorf("third = %s", ev.Kind)
	}
	if due, _ := s.DueResumes(ctx, now.Add(time.Hour)); len(due) != 0 {
		t.Errorf("due after giving up: %v", due)
	}

	// Cancel: an event only when something was pending.
	if _, err := s.ScheduleResume(ctx, th.ID, 2, at); err != nil {
		t.Fatal(err)
	}
	if e, err := s.CancelResume(ctx, th.ID); err != nil || e == nil || e.Kind != EventResumeCancelled {
		t.Errorf("cancel = %v, %v", e, err)
	}
	if e, err := s.CancelResume(ctx, th.ID); err != nil || e != nil {
		t.Errorf("cancel again = %v, %v", e, err)
	}
	if _, err := s.RescheduleResume(ctx, th.ID, now); !errors.Is(err, ErrNotFound) {
		t.Errorf("reschedule after cancel: %v", err)
	}

	// A completed turn resets the count once nothing is pending.
	if _, err := s.ScheduleResume(ctx, th.ID, 2, at); err != nil {
		t.Fatal(err)
	}
	_ = s.ClaimResume(ctx, th.ID)
	if err := s.ResetResumeAttempts(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	if ev, _ = s.ScheduleResume(ctx, th.ID, 2, at); json.Unmarshal(ev.Payload, &p) != nil || p.Attempt != 1 {
		t.Errorf("after reset = %s", ev.Payload)
	}
}
