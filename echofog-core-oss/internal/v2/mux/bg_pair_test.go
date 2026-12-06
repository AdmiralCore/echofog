package mux

import (
	"testing"
	"time"
)

// A phone in standby and its anchor, the time compressed 100 times (ten minutes are six seconds): the anchor sends no
// PING at all, the phone no more than bgPingsPer10Min, and the session lives.
func TestAStandbyPhoneAndItsAnchorExchangeFewPings(t *testing.T) {
	start, cap := bgKeepaliveStart, bgKeepaliveCap
	bgKeepaliveStart, bgKeepaliveCap = 250*time.Millisecond, 1200*time.Millisecond
	defer func() { bgKeepaliveStart, bgKeepaliveCap = start, cap }()
	pr := sessionPair(t, false, func(a, b *Config) {
		tm := Timers{Tick: 5 * time.Millisecond, KeepaliveMin: 190 * time.Millisecond, KeepaliveMax: 200 * time.Millisecond,
			PongMin: time.Second, FailSilence: 100 * time.Millisecond, PathDead: 600 * time.Millisecond}
		a.Timers, b.Timers = tm, tm
	})
	phone, anchor := pr.a, pr.b
	phone.SetBackgroundKeepalive(true)
	time.Sleep(200 * time.Millisecond) // the anchor hears of it
	p0, a0 := phone.pingsOut.Load(), anchor.pingsOut.Load()
	time.Sleep(6 * time.Second)
	if n := anchor.pingsOut.Load() - a0; n != 0 {
		t.Errorf("the anchor sent %d PINGs to a phone in standby", n)
	}
	if n := phone.pingsOut.Load() - p0; n > bgPingsPer10Min {
		t.Errorf("the phone sent %d PINGs, want at most %d", n, bgPingsPer10Min)
	}
	for _, s := range []*Session{phone, anchor} {
		if s.Err() != nil || len(pathIDs(s)) != 1 {
			t.Fatalf("the session did not live: %v, paths %v", s.Err(), pathIDs(s))
		}
	}
	// back in front the anchor asks again
	phone.SetBackgroundKeepalive(false)
	time.Sleep(200 * time.Millisecond)
	a1 := anchor.pingsOut.Load()
	time.Sleep(time.Second)
	if anchor.pingsOut.Load() == a1 && phone.pingsOut.Load() == p0 {
		t.Fatal("nobody pings after the return to the foreground")
	}
}
