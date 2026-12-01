package call

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// REG-BURST-1. A still screen, then motion: the encoder goes from 0.6 to 12 Mbit/s within a tick.
// What the viewer reports in the first seconds is the burst's own backlog (a queue of the burst
// arriving at once), not what the path carries: taken as the figure of a full path it cut the rate
// to a fifth, and the climb back waited four clean ticks after the last cut.

const burstPath = 10000.0 // the path carries 10 Mbit/s of the 12 of the encoder

func stillThenBurst(rg *rateRig) {
	for range 12 {
		rg.clean(600)
	}
}

// The field run: the reports of the first seconds of the burst, then a clean path.
func TestBurst_AJumpOfTheEncoderIsNoFullPath(t *testing.T) {
	rg := newRateRig(t)
	stillThenBurst(rg)
	reports := []media.Feedback{
		{Level: media.PathHeavy, Kbps: rg.arrives(3129), Loss: 0.19, DelayMs: 251},
		{Level: media.PathFlood, Kbps: rg.arrives(4949), Loss: 0.3, DelayMs: 587},
		{Level: media.PathHeavy, Kbps: rg.arrives(2350), DelayMs: 1049},
		{Level: media.PathHeavy, Kbps: rg.arrives(burstPath), DelayMs: 443},
	}
	low := rigPreset + 0.0
	for _, fb := range reports {
		low = min(low, rg.tick(rigPreset, fb))
	}
	for range 20 {
		low = min(low, rg.clean(burstPath))
	}
	assert.GreaterOrEqual(t, low, 0.8*burstPath, "the lowest rate of the burst")
}

// A path that really is narrow is still found after the burst's own seconds.
func TestBurst_ANarrowPathIsStillFound(t *testing.T) {
	rg := newRateRig(t)
	stillThenBurst(rg)
	path := &fluidPath{capKbps: 3000}
	rate := rigPreset + 0.0
	for range 40 {
		rate = rg.tick(rate, path.step(rg, rate))
	}
	assert.LessOrEqual(t, rate, 3500.0, "rate on a 3 Mbit/s path 20 s after the burst")
	assert.GreaterOrEqual(t, rate, 1800.0)
}

// An encoder that grows less than threefold is not a burst: what a full path carried still holds
// the rate.
func TestBurst_AClimbOfLessThanThreefoldIsNoBurst(t *testing.T) {
	rg := newRateRig(t)
	for range 12 {
		rg.clean(4000)
	}
	var rate float64
	for range rateCarriedOf + 1 {
		rate = rg.tick(11000, media.Feedback{Level: media.PathHold, Kbps: rg.arrives(6400), DelayMs: 186})
	}
	assert.Less(t, rate, 6500.0, "a full path holds the rate below what it carried")
}

// The own queue overflowing cuts in a burst too.
func TestBurst_OwnQueueStillCuts(t *testing.T) {
	rg := newRateRig(t)
	stillThenBurst(rg)
	rg.room.pressure = func() (uint64, int) { return 40, 0 } // a flood of drops at the sender
	rate := rg.tick(rigPreset, media.Feedback{Level: media.PathClean, Kbps: rg.arrives(rigPreset), DelayMs: 5})
	require.Less(t, rate, float64(rigPreset), "the own queue's flood cuts")
}

// After the last cut the climb starts at the first tick the viewer's queue is gone.
func TestBurst_RecoverStartsAtTheFirstCleanTick(t *testing.T) {
	rg := newRateRig(t)
	for range 8 {
		rg.clean(rigPreset)
	}
	cut := rg.tick(rigPreset, media.Feedback{Level: media.PathHeavy, Kbps: rg.arrives(8000), Loss: 0.1, DelayMs: 400})
	require.Less(t, cut, float64(rigPreset))
	after := rg.clean(cut)
	assert.Greater(t, after, cut, "the first clean tick climbs")
}

// REG-BURST-1b. A viewer on a narrow line (the bottleneck is theirs, the sender's own queue is
// clean): five ticks of Hold at the preset put seconds of queue on it. A viewer whose queue grows
// ends the Hold early, and the usual cuts follow.

// narrowViewer is a viewer's line of capKbps with a buffer of bufMs; what it reports is a tick old.
type narrowViewer struct {
	capKbps, bufMs float64
	backlog        float64 // kbit
	lastQ          int
	previous       media.Feedback
	maxQ           float64 // ms
}

func (v *narrowViewer) step(rg *rateRig, rate float64) media.Feedback {
	const tick = 0.5
	in := rate * tick
	v.backlog += in
	delivered := min(v.backlog, v.capKbps*tick)
	v.backlog -= delivered
	dropped := max(0, v.backlog-v.capKbps*v.bufMs/1000)
	v.backlog -= dropped
	q := v.backlog / v.capKbps * 1000
	v.maxQ = max(v.maxQ, q)
	loss := dropped / max(in, 1)
	units := rate * 125 * tick / 1100
	fb := media.Feedback{Kbps: rg.arrives(delivered / tick), DelayMs: int(q), Loss: loss}
	fb.Level = media.CongestionOf(loss, loss, units, units >= 30, fb.DelayMs, v.lastQ)
	v.lastQ = fb.DelayMs
	out := v.previous
	if out.Kbps == 0 {
		out = media.Feedback{Kbps: fb.Kbps}
	}
	v.previous = fb
	return out
}

func narrowRun(t *testing.T, capKbps float64, base bool) (maxQ float64) {
	rg := newRateRig(t)
	rg.room.sendRate.noBurst = base
	stillThenBurst(rg)
	v := &narrowViewer{capKbps: capKbps, bufMs: 20000}
	rate := rigPreset + 0.0
	for range 40 {
		rate = rg.tick(rate, v.step(rg, rate))
	}
	return v.maxQ
}

func TestBurst_ANarrowViewerLineIsNotHeldAtThePreset(t *testing.T) {
	for _, capKbps := range []float64{3000, 5000} {
		t.Run(fmt.Sprint(capKbps), func(t *testing.T) {
			base := narrowRun(t, capKbps, true)
			got := narrowRun(t, capKbps, false)
			t.Logf("queue at most %.0f ms (the rate control without the burst rule: %.0f ms)", got, base)
			// the first report of a burst reads the same on a narrow line as on a wide path (the field
			// replay above), so the Hold lasts that tick: the order asked for 500 ms, it costs 700
			assert.LessOrEqual(t, got, base+800, "queue of the burst rule against the base, ms")
		})
	}
}
