package app

import (
	"fmt"
	"testing"
	"time"
)

// A closed room's tombstone is bounded, but reaching the bound must not forget every closed room at
// once: a late "alive" for one of them would put it back into the list of the one who closed it.
// Evict by age first, then the oldest.
func TestClosedCallTombstonesEvictByAgeNotAllAtOnce(t *testing.T) {
	var b callBook
	base := time.Unix(1_000_000, 0)
	key := func(i int) string { return fmt.Sprintf("group\x00room-%d", i) }
	id := func(i int) string { return fmt.Sprintf("call_%d", i) }
	const extra = 88
	for i := 0; i < maxGroupCalls+extra; i++ {
		b.markEnded(key(i), id(i), base.Add(time.Duration(i)*time.Millisecond))
	}
	if got := len(b.ended); got > maxGroupCalls {
		t.Fatalf("%d tombstones are kept, the cap is %d", got, maxGroupCalls)
	}
	now := base.Add(time.Second)
	// the one that was closed last is remembered
	if !b.justEnded(key(maxGroupCalls+extra-1), id(maxGroupCalls+extra-1), now) {
		t.Fatal("the newest closed room was forgotten")
	}
	// and so is a recent one that a wipe-all would have thrown away with the oldest
	if !b.justEnded(key(400), id(400), now) {
		t.Fatal("a recent closed room was forgotten when the book filled up")
	}
	// the bound holds after more closings too
	for i := 0; i < 3*maxGroupCalls; i++ {
		b.markEnded(key(10_000+i), id(10_000+i), now.Add(time.Duration(i)*time.Millisecond))
	}
	if got := len(b.ended); got > maxGroupCalls {
		t.Fatalf("%d tombstones are kept after a burst, the cap is %d", got, maxGroupCalls)
	}
	last := 10_000 + 3*maxGroupCalls - 1
	now = now.Add(3 * maxGroupCalls * time.Millisecond)
	if !b.justEnded(key(last), id(last), now) {
		t.Fatal("the newest closed room was forgotten in the burst")
	}
}

// The expired tombstones go before a live one, so a book full of calls closed long ago does not
// push out a room closed a moment ago.
func TestClosedCallTombstonesDropExpiredBeforeAJustClosedRoom(t *testing.T) {
	var b callBook
	base := time.Unix(2_000_000, 0)
	for i := 0; i < maxGroupCalls; i++ {
		b.markEnded(fmt.Sprintf("g\x00room-%d", i), fmt.Sprintf("call_%d", i), base)
	}
	fresh := base.Add(callAliveFor + time.Second)
	b.markEnded("g\x00fresh", "call_fresh", fresh)
	if !b.justEnded("g\x00fresh", "call_fresh", fresh) {
		t.Fatal("a room closed a moment ago was pushed out by expired tombstones")
	}
	if got := len(b.ended); got != 1 {
		t.Fatalf("%d tombstones after the expired ones went, want 1", got)
	}
}
