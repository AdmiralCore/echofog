package mux

import (
	"testing"
	"time"
)

// An idle path in the background: the PING interval starts at 25 s, grows while the NAT holds and
// stops at 120 s. Ten minutes of fake time cost at most bgPingsPer10Min PINGs (the foreground
// keepalive of 12-24 s costs about 33; the anchor's 15 s, 40).
const bgPingsPer10Min = 8

func TestBackgroundKeepaliveGrowsToTheCapAndCostsFewPings(t *testing.T) {
	var b bgKeepalive
	if got := b.next(); got != bgKeepaliveStart {
		t.Fatalf("first interval %v, want %v", got, bgKeepaliveStart)
	}
	var now, pings = time.Duration(0), 0
	for now < 10*time.Minute {
		d := b.next()
		now += d
		pings++
		b.answered(d)
	}
	if pings > bgPingsPer10Min {
		t.Fatalf("%d pings in 10 minutes, want at most %d", pings, bgPingsPer10Min)
	}
	if got := b.next(); got != bgKeepaliveCap {
		t.Fatalf("settled interval %v, want %v", got, bgKeepaliveCap)
	}
}

// A PING that the NAT ate: the interval goes back to the last one that worked, and the growth stops
// there for good (it is the NAT timeout, not luck).
func TestBackgroundKeepaliveFallsBackToTheLastGoodInterval(t *testing.T) {
	var b bgKeepalive
	var good time.Duration
	for range 3 {
		d := b.next()
		b.answered(d)
		good = d
	}
	lost := b.next()
	b.lost(lost)
	if got := b.next(); got != good {
		t.Fatalf("after a lost PING %v, want the last good %v", got, good)
	}
	for range 5 {
		d := b.next()
		b.answered(d)
	}
	if got := b.next(); got > good {
		t.Fatalf("interval %v grew past the NAT limit %v", got, good)
	}
}

// A loss at the very first interval cannot go lower: the start stays.
func TestBackgroundKeepaliveNeverBelowTheStart(t *testing.T) {
	var b bgKeepalive
	b.lost(b.next())
	if got := b.next(); got != bgKeepaliveStart {
		t.Fatalf("got %v, want %v", got, bgKeepaliveStart)
	}
}

// In the background the PING may wait longer than PathDead: a path that is quiet only because this
// side asks rarely is not declared dead.
func TestBackgroundPathDeadFollowsTheInterval(t *testing.T) {
	if got := pathDeadAfter(time.Minute, false, 2*time.Minute); got != time.Minute {
		t.Fatalf("foreground: %v", got)
	}
	if got := pathDeadAfter(time.Minute, true, 25*time.Second); got != time.Minute {
		t.Fatalf("a short interval changes nothing: %v", got)
	}
	if got := pathDeadAfter(time.Minute, true, 2*time.Minute); got != 4*time.Minute {
		t.Fatalf("a long interval: %v", got)
	}
}
