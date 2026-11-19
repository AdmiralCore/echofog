package quicx

import (
	"os"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// STREAM-FIX-3 (F3): a line with jitter and no loss at all makes packets overtake each other by more than
// the 3 packets / 9/8 RTT the loss detector tolerates (fork: adaptive reordering tolerance with decay,
// internal/ackhandler/reorder_test.go holds the unit tests of that). These tests measure the line end to
// end through the real carriers.

// jitterRun offers 12 Mbit/s of datagrams over a 20 Mbit/s line with the given jitter and no loss, and
// returns what arrived.
func jitterRun(t *testing.T, kind string, j time.Duration, floor bool) float64 {
	t.Helper()
	const offered = 12.0
	up, down := newLink(20, 15*time.Millisecond, 0, 7), newLink(20, 15*time.Millisecond, 0, 8)
	up.jitter, down.jitter = j, j
	e := newLineEnv(t, kind, up, down)
	cConn, sConn := e.connect()
	c, s := e.wrap(cConn, true), e.wrap(sConn, false)
	bits := offerWith(t, c, s, offered, min(c.MaxDatagramSize(), 880), 3*time.Second, 9*time.Second, floor)
	t.Logf("%s jitter %v floor=%v: %.2f of %.1f Mbit/s, lost inside the sender %+v, dropped by the line %d",
		kind, j, floor, bits/1e6, offered, mux.LossOf(c), up.dropped.Load())
	return bits / 1e6
}

// Call media at 2 and 5 ms of jitter keeps 95 % of the offered rate on both carriers. (With the media
// floor of STREAM-FIX-2 this already held before the fork change; it stays as the guard of the real path.)
func TestCallMediaKeepsTheLineThroughSmallJitter(t *testing.T) {
	if testing.Short() {
		t.Skip("emulated line, several seconds per case")
	}
	for _, kind := range []string{"noise3", "reality2"} {
		for _, j := range []time.Duration{2 * time.Millisecond, 5 * time.Millisecond} {
			t.Run(kind+"/"+j.String(), func(t *testing.T) {
				if got := jitterRun(t, kind, j, true); got < 0.95*12 {
					t.Fatalf("delivered %.2f Mbit/s of 12 (need 95 %%)", got)
				}
			})
		}
	}
}

// The same without the media floor (datagrams the session does not count as call media, as on a relay
// leg): the connection's own controller alone. At 5 ms this stays at about 6.8 of 12 with or without the
// reordering tolerance: the sender sees only a few losses a second and is neither window- nor
// loss-limited, so the cap sits in BBR's pacing rate under jittery acknowledgements, not in the loss
// detector (STREAM-FIX-3 report). Kept as a measurement, run with ECHOFOG_MEASURE_JITTER=1.
func TestMeasureJitterWithoutTheMediaFloor(t *testing.T) {
	if os.Getenv("ECHOFOG_MEASURE_JITTER") == "" {
		t.Skip("measurement, set ECHOFOG_MEASURE_JITTER=1")
	}
	for _, kind := range []string{"noise3", "reality2"} {
		for _, j := range []time.Duration{2 * time.Millisecond, 5 * time.Millisecond} {
			t.Run(kind+"/"+j.String(), func(t *testing.T) { jitterRun(t, kind, j, false) })
		}
	}
}
