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

	turn, started, err := s.StartTurn(ctx, sess.ID, StartedByAgent)
	if err != nil || turn.Status != TurnRunning || turn.ThreadID != th.ID || turn.StartedBy != StartedByAgent {
		t.Fatalf("StartTurn = %+v, %v", turn, err)
	}
	if started.Kind != EventTurnStarted || started.TurnID == nil || *started.TurnID != turn.ID {
		t.Errorf("turn_started event = %+v", started)
	}
	if _, _, err := s.StartTurn(ctx, sess.ID, StartedByUser); !errors.Is(err, ErrTurnRunning) {
		t.Errorf("second running turn: err = %v, want ErrTurnRunning", err)
	}
	if _, _, err := s.StartTurn(ctx, sess.ID, "someone"); err == nil {
		t.Error("unknown starter accepted")
	}
	if got, err := s.RunningTurn(ctx, th.ID); err != nil || got.ID != turn.ID {
		t.Errorf("RunningTurn = %+v, %v", got, err)
	}

	usage := json.RawMessage(`{"input_tokens": 12, "output_tokens": 34}`)
	ended, endEvent, err := s.EndTurn(ctx, turn.ID, TurnCompleted, usage, "ignored for a completed turn")
	if err != nil || ended.Status != TurnCompleted || ended.EndedAt == nil || ended.FailureReason != "" {
		t.Fatalf("EndTurn = %+v, %v", ended, err)
	}
	var payload Turn
	if err := json.Unmarshal(endEvent.Payload, &payload); err != nil || endEvent.Kind != EventTurnEnded ||
		endEvent.Seq != started.Seq+1 || payload.Status != TurnCompleted {
		t.Errorf("turn_ended event = %+v (%v)", endEvent, err)
	}
	if string(ended.Usage) != string(usage) {
		t.Errorf("usage = %s, want %s", ended.Usage, usage)
	}
	if _, _, err := s.EndTurn(ctx, turn.ID, TurnFailed, nil, "x"); !errors.Is(err, ErrTurnEnded) {
		t.Errorf("end twice: err = %v, want ErrTurnEnded", err)
	}
	if _, _, err := s.EndTurn(ctx, 999999, TurnFailed, nil, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("end missing: err = %v, want ErrNotFound", err)
	}
	if _, err := s.RunningTurn(ctx, th.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("RunningTurn after end: err = %v, want ErrNotFound", err)
	}

	next, _, err := s.StartTurn(ctx, sess.ID, StartedByUser)
	if err != nil {
		t.Fatal(err)
	}
	failed, _, err := s.EndTurn(ctx, next.ID, TurnFailed, nil, "session crashed")
	if err != nil || failed.FailureReason != "session crashed" || failed.Usage != nil {
		t.Errorf("failed turn = %+v, %v", failed, err)
	}

	if _, err := s.EndSession(ctx, sess.ID, SessionStopped, "idle"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartTurn(ctx, sess.ID, StartedByUser); !errors.Is(err, ErrNotFound) {
		t.Errorf("turn in an ended session: err = %v, want ErrNotFound", err)
	}
}

func TestHostFramesApplyOnce(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)
	sess := newSession(t, s, th.ID, "token")
	if sess.HostAcked != 0 {
		t.Fatalf("new session HostAcked = %d", sess.HostAcked)
	}

	ev, err := s.AppendHostEvent(ctx, sess.ID, 1, nil, "sdk", json.RawMessage(`{"type":"assistant"}`))
	if err != nil || ev == nil || ev.Seq != 1 {
		t.Fatalf("AppendHostEvent = %+v, %v", ev, err)
	}
	if again, err := s.AppendHostEvent(ctx, sess.ID, 1, nil, "sdk", json.RawMessage(`{"type":"assistant"}`)); err != nil || again != nil {
		t.Errorf("resent frame: %+v, %v; want nothing recorded", again, err)
	}
	if ok, err := s.AckHostFrame(ctx, sess.ID, 2); !ok || err != nil {
		t.Errorf("AckHostFrame(2) = %v, %v", ok, err)
	}
	if ok, err := s.AckHostFrame(ctx, sess.ID, 2); ok || err != nil {
		t.Errorf("AckHostFrame(2) again = %v, %v; want false", ok, err)
	}
	if got, _ := s.Session(ctx, sess.ID); got.HostAcked != 2 {
		t.Errorf("HostAcked = %d, want 2", got.HostAcked)
	}
	if events, _ := s.EventsAfter(ctx, th.ID, 0, 10); len(events) != 1 {
		t.Errorf("%d events, want 1", len(events))
	}

	if _, err := s.EndSession(ctx, sess.ID, SessionStopped, "idle"); err != nil {
		t.Fatal(err)
	}
	if ev, err := s.AppendHostEvent(ctx, sess.ID, 3, nil, "sdk", json.RawMessage(`{}`)); err != nil || ev != nil {
		t.Errorf("frame from an ended session: %+v, %v; want nothing recorded", ev, err)
	}
}
