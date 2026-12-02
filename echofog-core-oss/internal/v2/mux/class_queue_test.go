package mux

import (
	"testing"
	"time"
)

func put(t *testing.T, q *ClassQueue, tag string, c Class, at time.Time) {
	t.Helper()
	q.Put([]byte(tag), c, at)
}

func takeAll(q *ClassQueue, now time.Time) []string {
	var out []string
	for {
		p, ok := q.Take(now)
		if !ok {
			return out
		}
		out = append(out, string(p))
	}
}

// A queue of datagrams that carries media hands out audio first, then the base layer, then the upper
// layers, and each class in the order it came.
func TestClassQueueServesAudioThenBaseThenUpper(t *testing.T) {
	q := NewClassQueue(16, 250*time.Millisecond)
	now := time.Now()
	put(t, q, "u1", ClassUpper, now)
	put(t, q, "b1", ClassBase, now)
	put(t, q, "a1", ClassAudio, now)
	put(t, q, "u2", ClassUpper, now)
	put(t, q, "a2", ClassAudio, now)
	put(t, q, "b2", ClassBase, now)
	got := takeAll(q, now)
	want := []string{"a1", "a2", "b1", "b2", "u1", "u2"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v, want %v", got, want)
		}
	}
}

// A datagram that waited longer than the age bound is dropped when its turn comes, and counted.
func TestClassQueueDropsWhatWaitedTooLong(t *testing.T) {
	q := NewClassQueue(16, 250*time.Millisecond)
	start := time.Now()
	put(t, q, "old", ClassBase, start)
	put(t, q, "fresh", ClassBase, start.Add(200*time.Millisecond))
	got := takeAll(q, start.Add(300*time.Millisecond))
	if len(got) != 1 || got[0] != "fresh" {
		t.Fatalf("got %v, want only the fresh one", got)
	}
	if q.Aged() != 1 {
		t.Fatalf("aged %d, want 1", q.Aged())
	}
}

// A full queue makes room for a more important datagram by dropping the oldest of the least important
// class; a datagram no more important than anything in it is the one dropped.
func TestClassQueueFullDropsUpperLayersFirst(t *testing.T) {
	q := NewClassQueue(3, time.Hour)
	now := time.Now()
	put(t, q, "u1", ClassUpper, now)
	put(t, q, "u2", ClassUpper, now)
	put(t, q, "b1", ClassBase, now)
	put(t, q, "a1", ClassAudio, now) // full: the oldest upper layer goes
	put(t, q, "u3", ClassUpper, now) // nothing in the queue is less important: this one is dropped
	got := takeAll(q, now)
	want := []string{"a1", "b1", "u2"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("got %v, want %v", got, want)
	}
	if q.Full() != 2 {
		t.Fatalf("full-queue drops %d, want 2", q.Full())
	}
}

// Audio and the base layer go last: with a queue of nothing but them, the oldest base datagram makes
// way for audio, and audio is never dropped for a base datagram.
func TestClassQueueKeepsAudioAboveTheBaseLayer(t *testing.T) {
	q := NewClassQueue(2, time.Hour)
	now := time.Now()
	put(t, q, "a1", ClassAudio, now)
	put(t, q, "a2", ClassAudio, now)
	put(t, q, "b1", ClassBase, now)  // dropped: audio fills the queue
	put(t, q, "a3", ClassAudio, now) // dropped: nothing is less important, the same class is not displaced
	got := takeAll(q, now)
	if len(got) != 2 || got[0] != "a1" || got[1] != "a2" {
		t.Fatalf("got %v, want [a1 a2]", got)
	}
}

// The age bound itself: a media datagram waits in a send queue for 250 ms at most (services.md §6.2).
func TestMaxDatagramAgeIs250Milliseconds(t *testing.T) {
	if MaxDatagramAge != 250*time.Millisecond {
		t.Fatalf("MaxDatagramAge = %v", MaxDatagramAge)
	}
}
