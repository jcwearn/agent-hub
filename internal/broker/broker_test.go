package broker

import (
	"encoding/json"
	"testing"

	"github.com/jcwearn/agent-hub/internal/store"
)

func TestFanOutByThread(t *testing.T) {
	b := New()
	a1, a2, other := b.Subscribe(1), b.Subscribe(1), b.Subscribe(2)

	b.PublishEvent(store.Event{ThreadID: 1, Seq: 5, Kind: "sdk", Payload: json.RawMessage(`{"x":1}`)})
	for _, s := range []*Sub{a1, a2} {
		m := <-s.C
		var e store.Event
		if err := json.Unmarshal(m.Data, &e); err != nil || m.Seq != 5 || e.Seq != 5 || string(e.Payload) != `{"x":1}` {
			t.Errorf("got %+v (%v)", m, err)
		}
	}
	if len(other.C) != 0 {
		t.Error("another thread's subscriber got the message")
	}

	b.Unsubscribe(a1)
	b.Unsubscribe(a1)
	if _, ok := <-a1.C; ok {
		t.Error("channel open after Unsubscribe")
	}
	b.Publish(1, Message{Kind: "delta"})
	if m := <-a2.C; m.Seq != 0 || m.Kind != "delta" {
		t.Errorf("live message = %+v", m)
	}
}

func TestSlowSubscriberDropped(t *testing.T) {
	b := New()
	slow, fast := b.Subscribe(1), b.Subscribe(1)
	for i := range buffer {
		b.Publish(1, Message{Seq: int64(i + 1)})
	}
	for range buffer {
		<-fast.C
	}
	b.Publish(1, Message{Seq: buffer + 1})

	if m := <-fast.C; m.Seq != buffer+1 {
		t.Errorf("fast subscriber got %+v", m)
	}
	n := 0
	for range slow.C {
		n++
	}
	if n != buffer {
		t.Errorf("slow subscriber got %d before being dropped, want %d", n, buffer)
	}
	b.Unsubscribe(slow)
	b.Unsubscribe(fast)
}
