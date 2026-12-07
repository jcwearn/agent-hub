package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestAppendEventSequence(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)
	other := newThread(t, s)

	const n = 40
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Go(func() {
			if _, err := s.AppendEvent(ctx, th.ID, nil, "sdk", json.RawMessage(fmt.Sprintf(`{"i":%d}`, i))); err != nil {
				errs <- err
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	events, err := s.EventsAfter(ctx, th.ID, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != n {
		t.Fatalf("got %d events, want %d", len(events), n)
	}
	for i, e := range events {
		if e.Seq != int64(i+1) {
			t.Fatalf("events[%d].Seq = %d: sequence has a gap or duplicate", i, e.Seq)
		}
	}

	// Each thread numbers its own events.
	first, err := s.AppendEvent(ctx, other.ID, nil, "sdk", json.RawMessage(`{}`))
	if err != nil || first.Seq != 1 {
		t.Errorf("other thread's first event = %+v, %v", first, err)
	}

	page, err := s.EventsAfter(ctx, th.ID, 10, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(page) != 5 || page[0].Seq != 11 || page[4].Seq != 15 {
		t.Errorf("EventsAfter(10, 5) = seqs %v", seqs(page))
	}
	if tail, _ := s.EventsAfter(ctx, th.ID, n, 10); len(tail) != 0 {
		t.Errorf("EventsAfter(last) = %v, want none", seqs(tail))
	}

	moved, err := s.Thread(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !moved.UpdatedAt.After(th.UpdatedAt) {
		t.Error("appending events did not move the thread's updated_at")
	}
}

func TestAppendEventRejects(t *testing.T) {
	s := openTestStore(t)
	ctx := t.Context()
	th := newThread(t, s)

	if _, err := s.AppendEvent(ctx, 999999, nil, "sdk", json.RawMessage(`{}`)); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing thread: err = %v, want ErrNotFound", err)
	}
	if _, err := s.AppendEvent(ctx, th.ID, nil, "sdk", json.RawMessage(`{not json`)); err == nil {
		t.Error("invalid JSON payload was accepted")
	}
	// A failed append must not burn a sequence number.
	e, err := s.AppendEvent(ctx, th.ID, nil, "sdk", json.RawMessage(`{"ok":true}`))
	if err != nil || e.Seq != 1 {
		t.Errorf("first good append = %+v, %v; want seq 1", e, err)
	}
	if string(e.Payload) != `{"ok": true}` {
		t.Errorf("payload round trip = %s", e.Payload)
	}
}

func seqs(events []Event) []int64 {
	out := make([]int64, len(events))
	for i, e := range events {
		out[i] = e.Seq
	}
	return out
}
