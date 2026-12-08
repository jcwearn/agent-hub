package store

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const clientA = "6f1c2f0e-3c56-4b7e-9d2a-1f3e5a7b9c01"

func TestCreateMessage(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)

	msg, ev, err := s.CreateMessage(ctx, th.ID, clientA, "  hello  ", "me@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	if msg.State != MessageQueued || msg.Text != "  hello  " || msg.ClientID != clientA {
		t.Errorf("message = %+v", msg)
	}
	if ev == nil || ev.Kind != EventUserMessage || ev.Seq != 1 || ev.TurnID != nil {
		t.Fatalf("event = %+v", ev)
	}
	var recorded Message
	if err := json.Unmarshal(ev.Payload, &recorded); err != nil || recorded.ID != msg.ID || recorded.Text != msg.Text {
		t.Errorf("event payload = %s (%v)", ev.Payload, err)
	}

	// A retried POST returns the same message and adds nothing.
	again, ev2, err := s.CreateMessage(ctx, th.ID, clientA, "hello, but resent", "me@example.com", nil)
	if err != nil || again.ID != msg.ID || ev2 != nil {
		t.Errorf("retry = %+v, %v, %v", again, ev2, err)
	}
	if events, _ := s.EventsAfter(ctx, th.ID, 0, 10); len(events) != 1 {
		t.Errorf("retry appended events: %v", seqs(events))
	}

	for name, tc := range map[string]struct {
		thread       int64
		client, text string
		want         error
	}{
		"blank":         {th.ID, "1c9d6a3e-0000-4000-8000-000000000001", " \n ", ErrInvalidMessage},
		"too long":      {th.ID, "1c9d6a3e-0000-4000-8000-000000000002", strings.Repeat("x", MaxMessageLen+1), ErrInvalidMessage},
		"bad client id": {th.ID, "not-a-uuid", "hi", ErrInvalidClientID},
		"no thread":     {999999, "1c9d6a3e-0000-4000-8000-000000000003", "hi", ErrNotFound},
	} {
		if _, _, err := s.CreateMessage(ctx, tc.thread, tc.client, tc.text, "me@example.com", nil); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.want)
		}
	}
}

func TestSettleMessages(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)

	first, _, err := s.CreateMessage(ctx, th.ID, clientA, "first", "me@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := s.CreateMessage(ctx, th.ID, "2a7e9b1c-5d3f-4e6a-8b0c-9d1e2f3a4b5c", "second", "me@example.com", nil)
	if err != nil {
		t.Fatal(err)
	}
	queued, err := s.QueuedMessages(ctx, th.ID)
	if err != nil || len(queued) != 2 || queued[0].ID != first.ID {
		t.Fatalf("QueuedMessages = %+v, %v", queued, err)
	}

	ev, err := s.MarkMessageDelivered(ctx, th.ID, first.ID)
	if err != nil || ev == nil || ev.Kind != EventMessageDelivered || ev.Seq != 3 {
		t.Fatalf("MarkMessageDelivered = %+v, %v", ev, err)
	}
	if ev, err := s.MarkMessageDelivered(ctx, th.ID, first.ID); err != nil || ev != nil {
		t.Errorf("deliver twice = %+v, %v; want no event", ev, err)
	}
	if ev, err := s.MarkMessageFailed(ctx, th.ID, first.ID, "x"); err != nil || ev != nil {
		t.Errorf("fail a delivered message = %+v, %v; want no event", ev, err)
	}

	ev, err = s.MarkMessageFailed(ctx, th.ID, second.ID, "session could not start")
	if err != nil || ev == nil || ev.Kind != EventMessageFailed {
		t.Fatalf("MarkMessageFailed = %+v, %v", ev, err)
	}
	if string(ev.Payload) != `{"id": 2, "reason": "session could not start"}` {
		t.Errorf("failed payload = %s", ev.Payload)
	}
	if queued, _ := s.QueuedMessages(ctx, th.ID); len(queued) != 0 {
		t.Errorf("still queued: %+v", queued)
	}
	if _, err := s.MarkMessageDelivered(ctx, th.ID, 999999); !errors.Is(err, ErrNotFound) {
		t.Errorf("deliver missing: err = %v, want ErrNotFound", err)
	}
	other := newThread(t, s)
	third, _, _ := s.CreateMessage(ctx, th.ID, "3b8f0c2d-6e4a-4f7b-9c1d-0e2f3a4b5c6d", "third", "me@example.com", nil)
	if _, err := s.MarkMessageDelivered(ctx, other.ID, third.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("deliver another thread's message: err = %v, want ErrNotFound", err)
	}
}
