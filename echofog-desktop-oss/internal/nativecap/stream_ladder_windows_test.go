package nativecap

import (
	"testing"
	"time"
)

// The ladder a running stream steps is the switched one, and it is fed the quantiser the stream measured. No GPU: the
// stream is bare.
func TestStreamStepsTheQuantiserLadder(t *testing.T) {
	for _, c := range []struct {
		env   string
		moves bool
	}{{"1", true}, {"", false}} {
		t.Setenv(ladderSwitch, c.env)
		s := &Stream{o: Options{Levels: testPresets}}
		s.bitrate.Store(35_000_000)
		now := time.Unix(1000, 0)
		lad := s.startLadder(lv("2160p60"))
		lad.start(35000, now)
		now = now.Add(10 * time.Second)
		var got Level
		var why string
		for i := 0; i < 10 && why == ""; i++ {
			now = now.Add(time.Second)
			s.st.QPAvg = 45
			if v, w, ok := s.stepLadder(lad, now); ok {
				got, why = v, w
			}
		}
		switch {
		case c.moves && (why != "quality" || got != lv("1440p60")):
			t.Fatalf("switched on: %dp%d %q, want 1440p60 for the quality", got.Height, got.FPS, why)
		case !c.moves && why != "":
			t.Fatalf("switched off: moved to %dp%d %q", got.Height, got.FPS, why)
		}
	}
}
