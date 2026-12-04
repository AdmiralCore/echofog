package nativecap

import (
	"testing"
	"time"
)

// qpRun feeds the ladder one second after another with the same average QP and rate, and returns the first change.
type qpRun struct {
	l   *ladder
	now time.Time
}

func newQPRun(top string, kbps int) *qpRun {
	l := newLadder(lv(top), testPresets)
	l.quality = true
	r := &qpRun{l: l, now: time.Unix(1000, 0)}
	l.start(kbps, r.now)
	r.now = r.now.Add(10 * time.Second)
	return r
}

// seconds runs n seconds; at is the second (from 1) of the first change, 0 when there was none.
func (r *qpRun) seconds(n int, qp float64, kbps int) (at int, got Level, why string) {
	for i := 1; i <= n; i++ {
		r.now = r.now.Add(time.Second)
		r.l.quantiser(qp, r.now)
		if v, w, ok := r.l.next(kbps, r.now); ok {
			return i, v, w
		}
	}
	return 0, Level{}, ""
}

func TestLadderQPGoesASizeDownAfterTheQuantiserHeldHigh(t *testing.T) {
	r := newQPRun("2160p60", 35000)
	at, got, why := r.seconds(20, 40, 35000)
	// the first second starts the hold: the change comes ladderQPHold after it
	if at != 4 || got != lv("1440p60") || why != "quality" || r.l.lowered() != "quality" {
		t.Fatalf("second %d: %dp%d %q (%q), want 1440p60 for the quality at second 4", at, got.Height, got.FPS, why, r.l.lowered())
	}
	// still high: the next step is not sooner than ladderQPGap, and the hold starts again
	at, got, _ = r.seconds(20, 40, 35000)
	if at < 3 || got != lv("1080p60") {
		t.Fatalf("the next step: second %d, %dp%d", at, got.Height, got.FPS)
	}
}

func TestLadderQPDoesNotSwingOnTheBorder(t *testing.T) {
	r := newQPRun("2160p60", 35000)
	for i := range 40 {
		qp := 40.0
		if i%3 == 2 {
			qp = 38
		}
		if at, got, _ := r.seconds(1, qp, 35000); at != 0 {
			t.Fatalf("a quantiser that does not stay high moved the stream to %dp%d", got.Height, got.FPS)
		}
	}
	r.seconds(1, 38, 35000)
	// an encoder that says nothing moves nothing
	r.seconds(3, 40, 35000)
	r.seconds(1, 0, 35000)
	if at, got, _ := r.seconds(3, 40, 35000); at != 0 {
		t.Fatalf("a second without a quantiser did not end the hold: %dp%d", got.Height, got.FPS)
	}
}

func TestLadderQPClimbsOnlyWithALowQuantiserAndTheRate(t *testing.T) {
	r := newQPRun("2160p60", 35000)
	r.seconds(10, 40, 35000)
	// between the thresholds: stays, however well the rate covers the top
	if at, got, _ := r.seconds(120, 30, 35000); at != 0 {
		t.Fatalf("climbed at QP 30 to %dp%d", got.Height, got.FPS)
	}
	// low, but the rate does not cover the top (2160p60 fits from 28 Mbit/s)
	if at, got, _ := r.seconds(60, 20, 21000); at != 0 {
		t.Fatalf("climbed without the rate to %dp%d", got.Height, got.FPS)
	}
	at, got, why := r.seconds(60, 20, 35000)
	if at == 0 || got != lv("2160p60") || why != "quality" || r.l.lowered() != "" {
		t.Fatalf("second %d: %dp%d %q (%q), want 2160p60 back", at, got.Height, got.FPS, why, r.l.lowered())
	}
	// that was a bad climb: down again at once, and the next climb waits twice as long
	if _, got, _ = r.seconds(20, 40, 35000); got != lv("1440p60") {
		t.Fatalf("down again: %dp%d", got.Height, got.FPS)
	}
	if at, _, _ = r.seconds(60, 20, 35000); at <= int(ladderClimb/time.Second)+1 {
		t.Fatalf("climbed after %d s, want the doubled wait", at)
	}
}

// The rate rule works under the quality's ceiling, and does not climb over it.
func TestLadderQPCeilingHoldsAgainstTheRate(t *testing.T) {
	r := newQPRun("2160p60", 35000)
	r.seconds(10, 40, 35000)
	if at, got, why := r.seconds(10, 30, 3000); at == 0 || why != "bitrate" || got.Height >= 1440 {
		t.Fatalf("the rate fell: second %d %dp%d %q", at, got.Height, got.FPS, why)
	}
	if at, got, _ := r.seconds(60, 30, 35000); at == 0 || got != lv("1440p60") {
		t.Fatalf("the rate came back: second %d %dp%d, want 1440p60", at, got.Height, got.FPS)
	}
	if at, got, _ := r.seconds(120, 30, 35000); at != 0 {
		t.Fatalf("the rate lifted the stream over the quality's ceiling to %dp%d", got.Height, got.FPS)
	}
}

// A size down never costs frames, and without a smaller size at the same rate there is nowhere to go.
func TestLadderQPKeepsTheFrameRate(t *testing.T) {
	r := newQPRun("1080p144", 24000)
	if at, got, _ := r.seconds(30, 45, 24000); at != 0 {
		t.Fatalf("a high quantiser took 1080p144 to %dp%d", got.Height, got.FPS)
	}
}

func TestLadderQPSwitch(t *testing.T) {
	for _, c := range []struct {
		env string
		on  bool
	}{{"", false}, {"0", false}, {"yes", false}, {"1", true}} {
		t.Setenv(ladderSwitch, c.env)
		if got := newStreamLadder(lv("2160p60"), testPresets).quality; got != c.on {
			t.Fatalf("%s=%q: quality %v", ladderSwitch, c.env, got)
		}
	}
	// off: a ladder moves for no quantiser
	r := newQPRun("2160p60", 35000)
	r.l.quality = false
	if at, got, _ := r.seconds(30, 50, 35000); at != 0 {
		t.Fatalf("switched off, moved to %dp%d", got.Height, got.FPS)
	}
}
