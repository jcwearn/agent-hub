package store

import (
	"errors"
	"testing"
)

func TestHandoffs(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	a, b := newThread(t, s), newThread(t, s)

	card := Handoff{ThreadID: a.ID, RequestID: "card-1", Title: "Apply the CRD", Why: "the session cannot reach the cluster",
		Branch: "agent/crd", Commands: []string{"kubectl apply -f crd.yaml"}, Expected: "the CRD exists"}
	if err := s.RaiseHandoff(ctx, card); err != nil {
		t.Fatal(err)
	}
	if err := s.RaiseHandoff(ctx, card); err != nil {
		t.Fatalf("raised again: %v", err)
	}
	if err := s.RaiseHandoff(ctx, Handoff{ThreadID: 999999, RequestID: "x", Title: "t", Why: "w", Expected: "e"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown thread: %v", err)
	}

	compose := func(h Handoff) string { return "answer to " + h.Title + ": " + h.Response }
	if _, _, _, err := s.AnswerHandoff(ctx, b.ID, "card-1", HandoffDone, "", "me", compose); !errors.Is(err, ErrNotFound) {
		t.Errorf("another thread's card: %v", err)
	}
	h, msg, events, err := s.AnswerHandoff(ctx, a.ID, "card-1", HandoffOutput, "created", "me", compose)
	if err != nil {
		t.Fatal(err)
	}
	if h.Status != HandoffDone || h.Response != HandoffOutput || h.ResponseText != "created" || h.DecidedBy != "me" ||
		h.MessageID == nil || *h.MessageID != msg.ID || h.Commands[0] != "kubectl apply -f crd.yaml" || h.Branch != "agent/crd" {
		t.Errorf("handoff = %+v", h)
	}
	if msg.Text != "answer to Apply the CRD: output" || msg.State != MessageQueued || msg.CreatedBy != "me" || msg.ThreadID != a.ID {
		t.Errorf("message = %+v", msg)
	}
	if len(events) != 2 || events[0].Kind != EventUserMessage || events[1].Kind != EventHandoffAnswered {
		t.Errorf("events = %+v", events)
	}
	if q, _ := s.QueuedMessages(ctx, a.ID); len(q) != 1 || q[0].ID != msg.ID {
		t.Errorf("queued = %+v", q)
	}
	if _, _, _, err := s.AnswerHandoff(ctx, a.ID, "card-1", HandoffDeclined, "", "me", compose); !errors.Is(err, ErrHandoffAnswered) {
		t.Errorf("answered twice: %v", err)
	}

	_ = s.RaiseHandoff(ctx, Handoff{ThreadID: a.ID, RequestID: "card-2", Title: "t", Why: "w", Expected: "e"})
	h, _, _, err = s.AnswerHandoff(ctx, a.ID, "card-2", HandoffDeclined, "not now", "me", compose)
	if err != nil || h.Status != HandoffDeclined || h.Commands == nil {
		t.Errorf("declined = %+v, %v", h, err)
	}
}
