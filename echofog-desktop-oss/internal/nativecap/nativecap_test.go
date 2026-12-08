package nativecap

import (
	"testing"
	"time"
)

func TestOutputSize(t *testing.T) {
	cases := []struct{ w, h, maxW, maxH, ow, oh int }{
		{2560, 1440, 2560, 1440, 2560, 1440},
		{2560, 1440, 1920, 1080, 1920, 1080},
		{1920, 1026, 2560, 1440, 1920, 1026}, // never enlarged
		{1921, 1027, 2560, 1440, 1920, 1026}, // even
		{3440, 1440, 2560, 1440, 2560, 1070}, // ultrawide: width bound
		{1080, 1920, 1920, 1080, 606, 1080},  // portrait: height bound
		{0, 0, 1280, 720, 1280, 720},
	}
	for _, c := range cases {
		if w, h := outputSize(c.w, c.h, c.maxW, c.maxH); w != c.ow || h != c.oh {
			t.Errorf("outputSize(%d, %d, %d, %d) = %dx%d, want %dx%d", c.w, c.h, c.maxW, c.maxH, w, h, c.ow, c.oh)
		}
	}
}

// A 144 Hz capture into a 120 fps beat: every beat sends, either on time or at the next picture.
func TestFrameClockKeepsTheTargetRateFromAFasterUnevenCapture(t *testing.T) {
	start := time.Unix(0, 0)
	c := newFrameClock(120, start)
	sent := 0
	// pictures every 1/144 s, but every 7th one is held back almost a refresh, as a busy
	// compositor does: the rate stays 144, the gaps do not
	period := time.Second / 144
	arrival := func(k int) time.Time {
		at := start.Add(time.Duration(k) * period)
		if k%7 == 0 {
			at = at.Add(period * 9 / 10)
		}
		return at
	}
	k := 1
	for now := start; now.Before(start.Add(10 * time.Second)); now = now.Add(100 * time.Microsecond) {
		for !now.Before(arrival(k)) {
			k++
			if c.captured() {
				c.sent(now)
				sent++
			}
		}
		if !now.Before(c.next) && c.beat(now) {
			c.sent(now)
			sent++
		}
	}
	if sent < 1150 || sent > 1201 {
		t.Fatalf("sent %d frames in 10 s, want about 1200", sent)
	}
}

func TestFrameClockRepeatsAStillPicture(t *testing.T) {
	start := time.Unix(0, 0)
	c := newFrameClock(60, start)
	sent := 0
	for now := start; now.Before(start.Add(2 * time.Second)); now = now.Add(time.Millisecond) {
		if !now.Before(c.next) && c.beat(now) {
			c.sent(now)
			sent++
		}
	}
	// one repeat per minFrameGap, not one per beat
	if want := int(2 * time.Second / minFrameGap); sent < want-2 || sent > want+1 {
		t.Fatalf("sent %d frames of a still picture in 2 s, want about %d", sent, want)
	}
}

// A quality change restarts the encoder; its totals carry on from the last ones.
func TestStatsAfterKeepsTotalsGrowing(t *testing.T) {
	first := Stats{Captured: 100, Encoded: 90, Sent: 90, Bytes: 1e6, EncodeSeconds: 0.4, Width: 1920}
	second := Stats{Captured: 5, Encoded: 4, Sent: 3, Bytes: 2e4, EncodeSeconds: 0.02, Width: 2560}
	got := second.After(first)
	if got.Captured != 105 || got.Sent != 93 || got.Bytes != 1_020_000 || got.Width != 2560 {
		t.Fatalf("got %+v", got)
	}
}

// CAPTURE-FIX-2 (P2): a frame sent only because the picture stood still for minFrameGap is a
// repeat; one sent for a new picture is not.
func TestFrameClockMarksRepeatsOfAStillPicture(t *testing.T) {
	t0 := time.Unix(0, 0)
	c := newFrameClock(30, t0)
	now := t0.Add(minFrameGap + time.Millisecond)
	if !c.beat(now) || !c.repeat {
		t.Fatalf("a beat after minFrameGap with nothing new: sent %v, repeat %v, want both", true, c.repeat)
	}
	c.sent(now)
	c.captured()
	now = now.Add(c.interval)
	if !c.beat(now) || c.repeat {
		t.Fatalf("a beat with a new picture is a repeat: %v", c.repeat)
	}
}

func TestStatsAfterAddsRepeats(t *testing.T) {
	got := Stats{Repeats: 4}.After(Stats{Repeats: 6})
	if got.Repeats != 10 {
		t.Fatalf("repeats %d, want 10", got.Repeats)
	}
}

// PIC-KF-0: the IDR frames the encoder made are counted with their size, and a restart adds them up.
func TestStatsCountKeyframeBytesAndKeepTheLargest(t *testing.T) {
	var s Stats
	s.noteKeyframe(100_000)
	s.noteKeyframe(147_000)
	s.noteKeyframe(90_000)
	if s.KeyBytes != 337_000 || s.KeyMaxBytes != 147_000 {
		t.Fatalf("key bytes %d max %d, want 337000 and 147000", s.KeyBytes, s.KeyMaxBytes)
	}
	later := Stats{KeyBytes: 50_000, KeyMaxBytes: 50_000, Keyframes: 1}
	got := later.After(s)
	if got.KeyBytes != 387_000 || got.KeyMaxBytes != 147_000 {
		t.Fatalf("after a restart: key bytes %d max %d, want 387000 and 147000 (the max is not a sum)", got.KeyBytes, got.KeyMaxBytes)
	}
}
