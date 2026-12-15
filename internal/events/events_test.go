// SPDX-License-Identifier: AGPL-3.0-only

package events

import "testing"

func TestReplayAndResync(t *testing.T) {
	b := NewBus(4)
	for i := 0; i < 3; i++ {
		b.Publish("x", i)
	}
	sub, replay, resync, seq := b.Subscribe(b.Epoch(), 1)
	if seq != b.Seq() {
		t.Fatalf("subscribe seq %d, bus seq %d", seq, b.Seq())
	}
	defer sub.Close()
	if resync || len(replay) != 2 || replay[0].Seq != 2 || replay[1].Seq != 3 {
		t.Fatalf("replay %+v resync %v", replay, resync)
	}
	for i := 0; i < 5; i++ {
		b.Publish("y", i) // seq 4..8; ring keeps 5..8
	}
	if _, _, resync, _ := b.Subscribe(b.Epoch(), 3); !resync {
		t.Fatal("expected resync when events were evicted")
	}
	s2, replay, resync, _ := b.Subscribe(b.Epoch(), 4)
	defer s2.Close()
	if resync || len(replay) != 4 || replay[0].Seq != 5 || replay[3].Seq != 8 {
		t.Fatalf("replay after wrap %+v resync %v", replay, resync)
	}
	if _, _, resync, _ := b.Subscribe("other-epoch", 8); !resync {
		t.Fatal("expected resync for a different epoch")
	}
	if _, _, resync, _ := b.Subscribe(b.Epoch(), 99); !resync {
		t.Fatal("expected resync for a sequence from the future")
	}
}

func TestLiveDeliveryAndOverflow(t *testing.T) {
	b := NewBus(16)
	sub, _, _, _ := b.Subscribe(b.Epoch(), 0)
	b.Publish("a", map[string]int{"v": 1})
	ev := <-sub.C()
	if ev.Type != "a" || string(ev.Data) != `{"v":1}` || ev.Seq != 1 {
		t.Fatalf("unexpected event %+v", ev)
	}
	for i := 0; i < subscriberBuffer+1; i++ {
		b.Publish("flood", i)
	}
	n := 0
	for range sub.C() {
		n++
	}
	if !sub.Overflowed() || n != subscriberBuffer {
		t.Fatalf("overflowed=%v delivered=%d", sub.Overflowed(), n)
	}
	sub.Close() // closing twice is safe
}
