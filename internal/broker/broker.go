// Package broker fans a thread's events out to the browsers watching it. It
// holds nothing: a subscriber that misses messages catches up from the
// database, so the broker can drop one that falls behind instead of
// buffering for it.
package broker

import (
	"encoding/json"
	"sync"

	"github.com/jcwearn/agent-hub/internal/store"
)

// buffer is how many messages a subscriber may fall behind before it is
// dropped. Token deltas arrive fast, so it is generous.
const buffer = 1024

// Message is one thing to send a subscriber. Seq is the event's sequence
// number, or 0 for live-only messages (token deltas) that are not stored.
type Message struct {
	Seq  int64
	Kind string
	Data json.RawMessage
}

// FromEvent wraps a stored event.
func FromEvent(e store.Event) Message {
	data, _ := json.Marshal(e)
	return Message{Seq: e.Seq, Kind: e.Kind, Data: data}
}

// Sub is one subscription. C is closed when the subscriber is dropped for
// falling behind, or unsubscribed.
type Sub struct {
	C        <-chan Message
	c        chan Message
	threadID int64
}

// Broker is an in-process pub/sub keyed by thread.
type Broker struct {
	mu   sync.Mutex
	subs map[int64]map[*Sub]struct{}
}

// New returns an empty Broker.
func New() *Broker {
	return &Broker{subs: map[int64]map[*Sub]struct{}{}}
}

// Subscribe starts receiving a thread's messages.
func (b *Broker) Subscribe(threadID int64) *Sub {
	c := make(chan Message, buffer)
	s := &Sub{C: c, c: c, threadID: threadID}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.subs[threadID] == nil {
		b.subs[threadID] = map[*Sub]struct{}{}
	}
	b.subs[threadID][s] = struct{}{}
	return s
}

// Unsubscribe stops a subscription. It is safe to call more than once.
func (b *Broker) Unsubscribe(s *Sub) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.remove(s)
}

func (b *Broker) remove(s *Sub) {
	subs := b.subs[s.threadID]
	if _, ok := subs[s]; !ok {
		return
	}
	delete(subs, s)
	if len(subs) == 0 {
		delete(b.subs, s.threadID)
	}
	close(s.c)
}

// Publish sends m to every subscriber of the thread, never blocking: a
// subscriber whose buffer is full is dropped.
func (b *Broker) Publish(threadID int64, m Message) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for s := range b.subs[threadID] {
		select {
		case s.c <- m:
		default:
			b.remove(s)
		}
	}
}

// PublishEvent publishes a stored event.
func (b *Broker) PublishEvent(e store.Event) {
	b.Publish(e.ThreadID, FromEvent(e))
}
