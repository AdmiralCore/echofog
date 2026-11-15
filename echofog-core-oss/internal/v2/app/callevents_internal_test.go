package app

import (
	"fmt"
	"testing"
	"time"
)

// ---- the registry itself (CALL-EVENTS-1) ---------------------------------------------------------------------

func TestTheRegistryHasTheThrowAndEveryTypeIsWellFormed(t *testing.T) {
	if callEventTypes["throw"] == nil {
		t.Fatal("the throw of MSG-FUN-7 is not in the registry")
	}
	for kind, et := range callEventTypes {
		if et.Kind != kind {
			t.Errorf("%s: filed under %q", et.Kind, kind)
		}
		if !et.NeverJournal {
			t.Errorf("%s: an ephemeral event that may reach the log", kind)
		}
		if et.Size <= 0 || et.Size > maxCallWire {
			t.Errorf("%s: size limit %d, want 1..%d", kind, et.Size, maxCallWire)
		}
		if et.Burst < 1 || et.Window <= 0 {
			t.Errorf("%s: rate %d per %v", kind, et.Burst, et.Window)
		}
		if et.Switch != "" && !knownSwitch(et.Switch) {
			t.Errorf("%s: switch %q is not a room switch", kind, et.Switch)
		}
	}
}

func TestTheLimiterAllowsTheBurstAndThenWaitsForTheWindow(t *testing.T) {
	l := newEventLimiter()
	now := time.Unix(1_800_000_000, 0)
	// a modified sender: ten times the rate of three per five seconds
	ok := 0
	for i := 0; i < 30; i++ {
		if l.admit("room\x00throw\x00a", 3, 5*time.Second, now) {
			ok++
		}
	}
	if ok != 3 {
		t.Fatalf("%d of 30 events in one instant admitted, want the burst of 3", ok)
	}
	// another sender has a counter of its own
	if !l.admit("room\x00throw\x00b", 3, 5*time.Second, now) {
		t.Fatal("one sender held another back")
	}
	// the window passes: the sender may send again
	if !l.admit("room\x00throw\x00a", 3, 5*time.Second, now.Add(5*time.Second)) {
		t.Fatal("a counter whose window had passed still refused")
	}
}

func TestTheLimiterKeepsABoundedNumberOfCounters(t *testing.T) {
	l := newEventLimiter()
	now := time.Unix(1_800_000_000, 0)
	for i := 0; i < 4*maxEventCounters; i++ {
		l.admit(fmt.Sprintf("room\x00throw\x00sender-%d", i), 1, 3*time.Second, now)
	}
	if n := l.size(); n > maxEventCounters {
		t.Fatalf("%d counters held, the bound is %d", n, maxEventCounters)
	}
	// counters whose window has passed make room again
	later := now.Add(10 * time.Second)
	if !l.admit("room\x00throw\x00fresh", 1, 3*time.Second, later) {
		t.Fatal("a new sender was refused although every old counter had expired")
	}
	if n := l.size(); n > maxEventCounters {
		t.Fatalf("%d counters held after expiry, the bound is %d", n, maxEventCounters)
	}
}
