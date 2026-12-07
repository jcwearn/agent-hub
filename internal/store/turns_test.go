package store

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestTurnLifecycle(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)
	sess := newSession(t, s, th.ID, "token")

	turn, err := s.StartTurn(ctx, sess.ID, StartedByAgent)
	if err != nil || turn.Status != TurnRunning || turn.ThreadID != th.ID || turn.StartedBy != StartedByAgent {
		t.Fatalf("StartTurn = %+v, %v", turn, err)
	}
	if _, err := s.StartTurn(ctx, sess.ID, StartedByUser); !errors.Is(err, ErrTurnRunning) {
		t.Errorf("second running turn: err = %v, want ErrTurnRunning", err)
	}
	if _, err := s.StartTurn(ctx, sess.ID, "someone"); err == nil {
		t.Error("unknown starter accepted")
	}
	if got, err := s.RunningTurn(ctx, th.ID); err != nil || got.ID != turn.ID {
		t.Errorf("RunningTurn = %+v, %v", got, err)
	}

	usage := json.RawMessage(`{"input_tokens": 12, "output_tokens": 34}`)
	ended, err := s.EndTurn(ctx, turn.ID, TurnCompleted, usage, "ignored for a completed turn")
	if err != nil || ended.Status != TurnCompleted || ended.EndedAt == nil || ended.FailureReason != "" {
		t.Fatalf("EndTurn = %+v, %v", ended, err)
	}
	if string(ended.Usage) != string(usage) {
		t.Errorf("usage = %s, want %s", ended.Usage, usage)
	}
	if _, err := s.EndTurn(ctx, turn.ID, TurnFailed, nil, "x"); !errors.Is(err, ErrTurnEnded) {
		t.Errorf("end twice: err = %v, want ErrTurnEnded", err)
	}
	if _, err := s.EndTurn(ctx, 999999, TurnFailed, nil, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("end missing: err = %v, want ErrNotFound", err)
	}
	if _, err := s.RunningTurn(ctx, th.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("RunningTurn after end: err = %v, want ErrNotFound", err)
	}

	next, err := s.StartTurn(ctx, sess.ID, StartedByUser)
	if err != nil {
		t.Fatal(err)
	}
	failed, err := s.EndTurn(ctx, next.ID, TurnFailed, nil, "session crashed")
	if err != nil || failed.FailureReason != "session crashed" || failed.Usage != nil {
		t.Errorf("failed turn = %+v, %v", failed, err)
	}

	if _, err := s.EndSession(ctx, sess.ID, SessionStopped, "idle"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.StartTurn(ctx, sess.ID, StartedByUser); !errors.Is(err, ErrNotFound) {
		t.Errorf("turn in an ended session: err = %v, want ErrNotFound", err)
	}
}
