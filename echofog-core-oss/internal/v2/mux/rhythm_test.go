package mux

import (
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// SURV-3: the idle rhythm of a session. A machine that emits PING every "uniform(12, 24)" seconds
// and PADDING every half a second to four seconds, forever, has a flat, recognisable beat even
// when each gap is drawn at random: the draws sit on the timer grid and the padding train never
// stops. These tests pin two properties the shape layer cannot express on its own: the timer grid
// itself is jittered (wire.md §7.1: periodic timers carry at least ±20 % uniform jitter), and after
// a long silence without data the padding train takes a random quiet window while keepalive PINGs
// keep the path alive (wire.md §6.4, §7.1, §9).

// frameLog observes frame writes of a session (the rhythm tests: PING and PADDING only).
type frameLog struct {
	mu     sync.Mutex
	events []frameEvent
}

type frameEvent struct {
	at  time.Time
	typ uint64
}

func (l *frameLog) observe(_ uint64, typ uint64, at time.Time) {
	l.mu.Lock()
	l.events = append(l.events, frameEvent{at: at, typ: typ})
	l.mu.Unlock()
}

func (l *frameLog) times(typ uint64) []time.Time {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []time.Time
	for _, e := range l.events {
		if e.typ == typ {
			out = append(out, e.at)
		}
	}
	return out
}

// watchFrames installs the observer on a session.
func watchFrames(s *Session) *frameLog {
	l := &frameLog{}
	f := l.observe
	s.observeSend.Store(&f)
	return l
}

// rhythmTimers are fast timers with a wide keepalive spread and liveness timeouts far beyond the
// test, so only the rhythm under test can end a path.
func rhythmTimers() Timers {
	t := fastTimers()
	t.Tick = 2 * time.Millisecond
	t.KeepaliveMin, t.KeepaliveMax = 40*time.Millisecond, 90*time.Millisecond
	t.PongMin = 2 * time.Second
	t.FailSilence = 30 * time.Second
	t.PathDead = 30 * time.Second
	t.NoPathGrace = 30 * time.Second
	return t
}

func gapsBetween(times []time.Time) []time.Duration {
	out := make([]time.Duration, 0, len(times))
	for i := 1; i < len(times); i++ {
		out = append(out, times[i].Sub(times[i-1]))
	}
	return out
}

// TestKeepaliveRhythmHasNoNarrowPeak collects the PING intervals of a live session and checks that
// they spread over the keepalive range instead of piling into one bucket, and that they are not
// locked to the timer grid.
func TestKeepaliveRhythmHasNoNarrowPeak(t *testing.T) {
	pr := sessionPair(t, false, func(a, b *Config) {
		a.Timers = rhythmTimers()
		// Only side A keeps alive here: a PONG reply also counts as a send on its path, so the
		// peer's rhythm would otherwise postpone A's own PINGs and blur the sample.
		b.Timers = rhythmTimers()
		b.Timers.KeepaliveMin, b.Timers.KeepaliveMax = 30*time.Second, 30*time.Second
	})
	log := watchFrames(pr.a)
	time.Sleep(3 * time.Second)

	intervals := gapsBetween(log.times(frame.TypePing))
	if len(intervals) < 12 {
		t.Fatalf("%d PING intervals, want at least 12: the session is not keeping alive", len(intervals))
	}

	// No narrow peak: divide the keepalive range into five buckets and require that the busiest
	// one holds at most 55 % of the intervals. A fixed 15 s timer (or any single value) would put
	// everything into one bucket.
	const bins = 5
	lo, hi := 40*time.Millisecond, 90*time.Millisecond
	counts := make([]int, bins)
	for _, d := range intervals {
		if d < lo {
			d = lo
		}
		if d > hi {
			d = hi
		}
		i := int((d - lo) * bins / (hi - lo))
		if i >= bins {
			i = bins - 1
		}
		counts[i]++
	}
	busiest, nonEmpty := 0, 0
	for _, n := range counts {
		if n > busiest {
			busiest = n
		}
		if n > 0 {
			nonEmpty++
		}
	}
	if busiest*100 > 55*len(intervals) {
		t.Fatalf("PING intervals have a narrow peak: %v of %d", counts, len(intervals))
	}
	if nonEmpty < bins-1 {
		t.Fatalf("PING intervals do not spread over the range: %v of %d", counts, len(intervals))
	}

	// The timer itself is jittered: intervals must not all be integer multiples of Tick. A fixed
	// ticker makes every send land on the same grid, which is the pattern a passive observer
	// aggregates over a long capture.
	tick := rhythmTimers().Tick
	offGrid := 0
	for _, d := range intervals {
		r := d % tick
		if r > tick/2 {
			r = tick - r
		}
		if r > tick/4 {
			offGrid++
		}
	}
	if offGrid*4 < len(intervals) {
		t.Fatalf("PING intervals stay on the %v timer grid (%d of %d off it)", tick, offGrid, len(intervals))
	}

	if ids, _, ok := pr.a.Paths(); !ok || len(ids) == 0 {
		t.Fatal("the idle session lost its path")
	}
	if _, err := pr.a.Ping(ctxT(t)); err != nil {
		t.Fatalf("the idle session stopped answering PING: %v", err)
	}
}

// TestIdlePaddingPausesInLongSilence pins the quiet window: after the configured silence the
// sender stops emitting PADDING-only frames for a random while, then resumes; keepalive PINGs
// continue through the window, so the path is not declared dead.
func TestIdlePaddingPausesInLongSilence(t *testing.T) {
	const quietAfter, pause = 40 * time.Millisecond, 60 * time.Millisecond
	pr := sessionPair(t, false, func(a, b *Config) {
		for _, c := range []*Config{a, b} {
			c.Features = append(c.Features, frame.FeatureIdlePadding)
			c.Timers = rhythmTimers()
			c.Timers.KeepaliveMin, c.Timers.KeepaliveMax = 20*time.Millisecond, 30*time.Millisecond
		}
		a.IdlePad = func() (time.Duration, int, bool) { return 2 * time.Millisecond, 16, true }
		a.IdlePadQuietAfter = quietAfter
		a.IdlePadPause = pause
	})
	log := watchFrames(pr.a)
	time.Sleep(800 * time.Millisecond)

	pads := log.times(frame.TypePadding)
	if len(pads) < 5 {
		t.Fatalf("only %d PADDING frames: idle padding did not run", len(pads))
	}
	gaps := gapsBetween(pads)

	// The pause must be longer than a padding gap can ever be (2 ms plus scheduling).
	pauseAt, pauseLen := -1, time.Duration(0)
	for i, g := range gaps {
		if g > pauseLen {
			pauseAt, pauseLen = i, g
		}
	}
	if pauseLen < pause/2 {
		t.Fatalf("longest gap between PADDING frames is %v, want a quiet window of at least %v", pauseLen, pause/2)
	}

	// Keepalive traffic continues inside the window: the path is quiet, not dead. PINGs (and the
	// PONGs that answer the peer's PINGs) are the reason the session survives the pause.
	start, end := pads[pauseAt], pads[pauseAt+1]
	keepaliveIn := 0
	for _, typ := range []uint64{frame.TypePing, frame.TypePong} {
		for _, p := range log.times(typ) {
			if p.After(start) && p.Before(end) {
				keepaliveIn++
			}
		}
	}
	if keepaliveIn == 0 {
		t.Fatalf("no PING or PONG during the %v padding pause: the path was left without a liveness check", pauseLen)
	}

	// Traffic ends the quiet window at once: a data frame brings padding back.
	st, err := pr.a.OpenStream(ctxT(t), 3, 2)
	if err != nil {
		t.Fatal(err)
	}
	mark := time.Now()
	if err := st.WriteFrame(0x40, 0, deliver(1, "after silence")); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		for _, p := range log.times(frame.TypePadding) {
			if p.After(mark) {
				return true
			}
		}
		return false
	})

	if ids, _, ok := pr.a.Paths(); !ok || len(ids) == 0 {
		t.Fatal("the paused session lost its path")
	}
	if _, err := pr.a.Ping(ctxT(t)); err != nil {
		t.Fatalf("the paused session stopped answering PING: %v", err)
	}
}
