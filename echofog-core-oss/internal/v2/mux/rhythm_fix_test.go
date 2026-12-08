package mux

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// SURV-3 fix 1: the findings of the acceptance. The quiet window must cover the whole
// uniform(0.5, 1.5)·mean range (both bounds, not only the lower one); zero takes the default and
// only a negative setting disables the pause; a PADDING datagram is rhythm, not data, in either
// direction.

// TestDrawIdlePadPauseCoversBothHalves pins both bounds of the quiet window: the draw is
// uniform(½·mean, 1½·mean), so the upper half around the mean must be reachable too. A cap at the
// mean (the old uniform(½, 1)·mean) leaves the upper half empty.
func TestDrawIdlePadPauseCoversBothHalves(t *testing.T) {
	const mean = 90 * time.Second
	const draws = 2000
	lo, hi := mean/2, 3*mean/2

	minD, maxD := hi, time.Duration(0)
	aboveMean := 0
	for i := 0; i < draws; i++ {
		d := drawIdlePadPause(mean)
		if d < lo || d > hi {
			t.Fatalf("draw %d = %v is outside uniform(0.5, 1.5)×%v = [%v, %v]", i, d, mean, lo, hi)
		}
		if d < minD {
			minD = d
		}
		if d > maxD {
			maxD = d
		}
		if d > mean {
			aboveMean++
		}
	}
	if maxD < mean+mean/10 {
		t.Fatalf("longest of %d draws is %v: the upper half of [%v, %v] is never reached", draws, maxD, lo, hi)
	}
	if minD > mean/2+mean/20 {
		t.Fatalf("shortest of %d draws is %v: the lower half of [%v, %v] is never reached", draws, minD, lo, hi)
	}
	if aboveMean*10 < draws {
		t.Fatalf("only %d of %d draws are above the mean %v: the distribution is skewed low", aboveMean, draws, mean)
	}

	// A sub-half-nanosecond mean cannot be halved: the draw is the mean itself, never a panic.
	if d := drawIdlePadPause(time.Nanosecond); d != time.Nanosecond {
		t.Fatalf("draw(%v) = %v, want the mean", time.Nanosecond, d)
	}
}

// TestIdlePadPauseSettingsZeroAndNegative pins the Go idiom: zero is "use the default", only a
// negative value disables the pause.
func TestIdlePadPauseSettingsZeroAndNegative(t *testing.T) {
	big := rhythmTimers()
	big.KeepaliveMin, big.KeepaliveMax = 30*time.Second, 30*time.Second

	pr := sessionPair(t, false, func(a, b *Config) {
		for _, c := range []*Config{a, b} {
			c.Timers = big
		}
		a.IdlePadQuietAfter = 0
		a.IdlePadPause = 0
	})
	a := pr.a
	a.mu.Lock()
	if a.cfg.IdlePadQuietAfter != defaultIdlePadQuietAfter || a.cfg.IdlePadPause != defaultIdlePadPause {
		got := [2]time.Duration{a.cfg.IdlePadQuietAfter, a.cfg.IdlePadPause}
		a.mu.Unlock()
		t.Fatalf("zero settings became %v/%v, want the defaults %v/%v",
			got[0], got[1], defaultIdlePadQuietAfter, defaultIdlePadPause)
	}
	now := time.Now()
	a.lastData.Store(now.Add(-defaultIdlePadQuietAfter - time.Second).UnixNano())
	a.idlePadPauseUntil, a.idlePadNextPause = time.Time{}, time.Time{}
	if a.idlePadAllowed(now) {
		a.mu.Unlock()
		t.Fatal("a zero (default) setting did not take a quiet window after IdlePadQuietAfter without data")
	}
	if a.idlePadPauseUntil.IsZero() {
		a.mu.Unlock()
		t.Fatal("a zero (default) setting left the quiet window unset")
	}
	a.mu.Unlock()

	off := sessionPair(t, false, func(a, b *Config) {
		for _, c := range []*Config{a, b} {
			c.Timers = big
		}
		a.IdlePadQuietAfter = -1
		a.IdlePadPause = -1
	})
	b := off.a
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cfg.IdlePadQuietAfter != -1 || b.cfg.IdlePadPause != -1 {
		t.Fatalf("a negative setting became %v/%v, want it passed through",
			b.cfg.IdlePadQuietAfter, b.cfg.IdlePadPause)
	}
	b.lastData.Store(now.Add(-24 * time.Hour).UnixNano())
	b.idlePadPauseUntil, b.idlePadNextPause = time.Time{}, time.Time{}
	if !b.idlePadAllowed(now) {
		t.Fatal("a negative setting did not disable the quiet window")
	}
	if !b.idlePadPauseUntil.IsZero() {
		t.Fatalf("a negative setting took a quiet window until %v", b.idlePadPauseUntil)
	}
}

// TestDgramPaddingIsNotData checks the counter, not a producer (there is none yet): a PADDING
// datagram must not move the data clock of the sender or of the receiver, while a real datagram
// must move both. Otherwise a padding producer keeps postponing its own quiet window.
func TestDgramPaddingIsNotData(t *testing.T) {
	const sentinel = int64(1700000000000000000) // a fixed past instant
	for _, sealed := range []bool{false, true} {
		pr := sessionPair(t, sealed, func(a, b *Config) {
			for _, c := range []*Config{a, b} {
				c.Timers = rhythmTimers()
				c.Timers.KeepaliveMin, c.Timers.KeepaliveMax = 30*time.Second, 30*time.Second
			}
		})
		pr.a.lastData.Store(sentinel)
		pr.b.lastData.Store(sentinel)
		for i := 0; i < 3; i++ {
			if err := pr.a.SendDatagram(frame.DgramPadding, make([]byte, 8)); err != nil {
				t.Fatalf("sealed=%v: %v", sealed, err)
			}
		}
		time.Sleep(100 * time.Millisecond)
		if got := pr.a.lastData.Load(); got != sentinel {
			t.Fatalf("sealed=%v: sending PADDING datagrams moved the data clock of the sender", sealed)
		}
		if got := pr.b.lastData.Load(); got != sentinel {
			t.Fatalf("sealed=%v: receiving PADDING datagrams moved the data clock of the receiver", sealed)
		}

		// A real datagram is data in both directions.
		if err := pr.a.SendDatagram(frame.DgramCallAudio, []byte("unit")); err != nil {
			t.Fatalf("sealed=%v: %v", sealed, err)
		}
		d, err := pr.b.ReceiveDatagram(ctxT(t))
		if err != nil || d.Type != frame.DgramCallAudio {
			t.Fatalf("sealed=%v: %+v %v", sealed, d, err)
		}
		if pr.a.lastData.Load() == sentinel {
			t.Fatalf("sealed=%v: sending a real datagram did not move the data clock of the sender", sealed)
		}
		if pr.b.lastData.Load() == sentinel {
			t.Fatalf("sealed=%v: receiving a real datagram did not move the data clock of the receiver", sealed)
		}
	}
}
