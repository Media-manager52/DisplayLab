// SPDX-License-Identifier: AGPL-3.0-only

// Package events is an in-process event bus with sequence numbers and a
// replay buffer. Clients that reconnect send the last sequence number they
// saw and receive what they missed; if that is no longer buffered, or the
// process restarted (different epoch), they are told to resynchronise from
// the REST API.
package events

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"sync"
	"time"
)

// Event is one published event.
type Event struct {
	Seq  uint64          `json:"seq"`
	Time time.Time       `json:"time"`
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// Bus distributes events to subscribers.
type Bus struct {
	mu     sync.Mutex
	epoch  string
	seq    uint64
	ring   []Event
	next   int
	filled bool
	subs   map[*Subscription]struct{}
}

// DefaultBufferSize is the number of events kept for replay.
const DefaultBufferSize = 4096

// subscriberBuffer is the per-subscriber channel capacity. A subscriber that
// falls further behind is disconnected and must resynchronise.
const subscriberBuffer = 512

// NewBus returns a bus keeping size events for replay.
func NewBus(size int) *Bus {
	if size <= 0 {
		size = DefaultBufferSize
	}
	var b [8]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never returns an error
	return &Bus{epoch: hex.EncodeToString(b[:]), ring: make([]Event, size), subs: map[*Subscription]struct{}{}}
}

// Epoch identifies this bus instance. Sequence numbers are only comparable
// within one epoch.
func (b *Bus) Epoch() string { return b.epoch }

// Publish marshals data and delivers the event. Data must be JSON
// encodable; a marshalling failure is a programming error and panics.
func (b *Bus) Publish(typ string, data any) Event {
	raw, err := json.Marshal(data)
	if err != nil {
		panic("events: unencodable payload for " + typ + ": " + err.Error())
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seq++
	ev := Event{Seq: b.seq, Time: time.Now().UTC(), Type: typ, Data: raw}
	b.ring[b.next] = ev
	b.next = (b.next + 1) % len(b.ring)
	if b.next == 0 {
		b.filled = true
	}
	for s := range b.subs {
		select {
		case s.ch <- ev:
		default:
			// Too slow: drop the subscriber rather than block publishers.
			delete(b.subs, s)
			s.overflowed = true
			close(s.ch)
		}
	}
	return ev
}

// Subscription receives events in order. C is closed when the subscription
// ends; Overflowed reports whether that happened because it fell behind.
type Subscription struct {
	bus        *Bus
	ch         chan Event
	overflowed bool
}

// C returns the event channel.
func (s *Subscription) C() <-chan Event { return s.ch }

// Overflowed reports whether the subscriber was dropped for falling behind.
// Call it only after C is closed.
func (s *Subscription) Overflowed() bool {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	return s.overflowed
}

// Close ends the subscription.
func (s *Subscription) Close() {
	s.bus.mu.Lock()
	defer s.bus.mu.Unlock()
	if _, ok := s.bus.subs[s]; ok {
		delete(s.bus.subs, s)
		close(s.ch)
	}
}

// Subscribe starts a subscription. If epoch matches and since is still
// buffered, the missed events after since are returned for replay and
// resync is false. Otherwise resync is true and the client must reload
// state; it still receives all events published from now on.
func (b *Bus) Subscribe(epoch string, since uint64) (sub *Subscription, replay []Event, resync bool, seq uint64) {
	b.mu.Lock()
	defer b.mu.Unlock()
	sub = &Subscription{bus: b, ch: make(chan Event, subscriberBuffer)}
	b.subs[sub] = struct{}{}
	// seq is taken under the same lock as the subscription: every later
	// event reaches the subscriber, every earlier one is in replay or lost.
	if epoch != b.epoch || since > b.seq {
		return sub, nil, true, b.seq
	}
	oldest := b.oldestLocked()
	if since+1 < oldest {
		return sub, nil, true, b.seq
	}
	for s := since + 1; s <= b.seq; s++ {
		replay = append(replay, b.atLocked(s))
	}
	return sub, replay, false, b.seq
}

// Seq returns the last published sequence number.
func (b *Bus) Seq() uint64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.seq
}

func (b *Bus) oldestLocked() uint64 {
	if !b.filled {
		return 1
	}
	return b.seq - uint64(len(b.ring)) + 1
}

func (b *Bus) atLocked(seq uint64) Event {
	// The event with sequence seq sits len(ring) slots behind next when the
	// ring is full; compute its index relative to the newest event.
	newestIdx := (b.next - 1 + len(b.ring)) % len(b.ring)
	back := int(b.seq - seq)
	return b.ring[(newestIdx-back+len(b.ring))%len(b.ring)]
}
