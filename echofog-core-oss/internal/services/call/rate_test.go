package call

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// step runs n ticks at one level and returns the rate.
func step(r *sendRateState, n int, level congestion) float64 {
	for i := 0; i < n; i++ {
		r.kbps = r.next(10000, 600, level)
	}
	return r.kbps
}

func TestSendRate_CutsGentlyThenWaitsAndClimbsBackToThePreset(t *testing.T) {
	r := &sendRateState{}
	assert.Equal(t, 10000.0, step(r, 1, pathClean), "starts at the preset")

	r.sinceCut = rateCooldown + 1
	assert.Equal(t, 9000.0, step(r, 1, pathMild), "a few drops cut a little")
	assert.Equal(t, 9000.0, step(r, rateCooldown, pathMild), "then it waits for the cut to show")
	assert.Equal(t, 9000.0, step(r, rateCleanRun-1, pathClean), "no climbing right after a small cut")
	assert.Equal(t, 6750.0, step(r, 1, pathHeavy), "a full queue cuts more")

	assert.Greater(t, step(r, 1, pathClean), 6750.0, "after a deep cut the climb starts at the first clean tick (REG-BURST-1)")

	assert.Equal(t, 600.0, step(r, 200, pathHeavy), "never below the floor")
	assert.Equal(t, 10000.0, step(r, 400, pathClean), "never above the preset")
}

// A link that carried 15 of a 20 Mbit/s preset: after the trouble the rate climbs fast to well
// below where it began, then slowly, instead of ten seconds back into the same overflow.
func TestSendRate_ClimbsSlowlyBackToWhereTroubleBegan(t *testing.T) {
	r := &sendRateState{}
	assert.Equal(t, 20000.0, stepCap(r, 1, 20000, pathClean))
	r.sinceCut = rateCooldown + 1
	assert.Equal(t, 15000.0, stepCap(r, 1, 20000, pathHeavy))
	assert.Equal(t, 20000.0, r.ceiling, "the rate the trouble began at")

	stepCap(r, rateCleanRun+2, 20000, pathClean) // the climb began three ticks sooner (REG-BURST-1)
	assert.Less(t, r.kbps, 19400.0, "fast only up to near that rate")
	assert.GreaterOrEqual(t, r.kbps, 20000*rateNearCeil)
	at := r.kbps
	stepCap(r, 10, 20000, pathClean)
	assert.Less(t, r.kbps, at*1.25, "then two percent a tick")

	stepCap(r, rateCeilingTTL, 20000, pathClean)
	assert.Zero(t, r.ceiling, "forgotten after a while clean")
	assert.Equal(t, 20000.0, r.kbps)
}

// An overflowing queue halves the rate at once, even right after another cut, and a trouble that
// goes on does not drag the remembered rate down to where it ended.
func TestSendRate_FloodHalvesAndKeepsTheFirstMark(t *testing.T) {
	r := &sendRateState{}
	stepCap(r, 1, 20000, pathClean)
	r.sinceCut = rateCooldown + 1
	assert.Equal(t, 18000.0, stepCap(r, 1, 20000, pathMild))
	assert.Equal(t, 9000.0, stepCap(r, 1, 20000, pathFlood), "no cooldown for an overflow")
	stepCap(r, 30, 20000, pathHeavy)
	assert.Equal(t, 20000.0, r.ceiling, "the mark of the trouble's first cut")
	assert.Equal(t, 600.0, r.kbps)
	stepCap(r, rateCleanRun+40, 20000, pathClean)
	assert.Greater(t, r.kbps, 5000.0, "from a deep cut it climbs fast")
}

func stepCap(r *sendRateState, n int, capKbps float64, level congestion) float64 {
	for i := 0; i < n; i++ {
		r.kbps = r.next(capKbps, 600, level)
	}
	return r.kbps
}

// Once the rate is well past where the last trouble began, the link carries more now: the mark is
// forgotten and the climb is fast again, not two percent a tick for half a minute.
func TestSendRate_ForgetsAMarkItPassed(t *testing.T) {
	r := &sendRateState{kbps: 9000, ceiling: 10000, clean: rateCleanRun, sinceCut: rateCooldown + 1}
	for i := 0; r.ceiling != 0 && i < 100; i++ {
		r.kbps = r.next(30000, rateFloorKbps, pathClean)
	}
	assert.Zero(t, r.ceiling)
	assert.Greater(t, r.kbps, 10000*ratePastCeil)
	at := r.kbps
	r.kbps = r.next(30000, rateFloorKbps, pathClean)
	assert.InDelta(t, at*rateClimb, r.kbps, 1)
}

// A hold (a viewer's path loses a little or queues) neither cuts nor climbs.
func TestSendRate_HoldKeepsTheRate(t *testing.T) {
	r := &sendRateState{kbps: 8000, clean: rateCleanRun, sinceCut: rateCooldown + 1}
	for i := 0; i < 10; i++ {
		r.kbps = r.next(30000, rateFloorKbps, pathHold)
	}
	assert.Equal(t, 8000.0, r.kbps)
}

// CC-2a-lite. A path found full (its viewer queues at what arrives) is not probed at its capacity:
// the rate goes to nine tenths of what the path carried and climbs no higher while that figure is
// fresh; then it probes past it two percent a tick, and forgets it once well past.
func TestSendRate_StaysBelowWhatAFullPathCarried(t *testing.T) {
	r := &sendRateState{kbps: 3400, clean: rateCleanRun, sinceCut: rateCooldown + 1}
	r.kbps = r.step(12000, 600, pathHold, 3000)
	assert.Equal(t, 2700.0, r.kbps, "a hold with a queue: nine tenths of what the path carried")
	for i := 0; i < rateCarriedTTL-1; i++ {
		r.kbps = r.step(12000, 600, pathClean, 0)
	}
	assert.Equal(t, 2700.0, r.kbps, "no probe at the capacity while the figure is fresh")
	r.kbps = r.step(12000, 600, pathClean, 0)
	assert.InDelta(t, 2700*rateProbe, r.kbps, 1, "then a slow probe past it")
	// well past it too: a 4K60 stream that left it behind at 1.1 x climbed six percent a tick
	// straight into its link and froze 1.4 s (CC-2a-lite stand, iteration 1)
	for r.clean < rateCeilingTTL-1 {
		at := r.kbps
		r.kbps = r.step(12000, 600, pathClean, 0)
		require.LessOrEqual(t, r.kbps, at*rateProbe+1e-9, "a slow probe while the figure is known (clean %d)", r.clean)
	}
	assert.Greater(t, r.kbps, 3000*ratePastCeil)
	r.kbps = r.step(12000, 600, pathClean, 0)
	assert.Zero(t, r.carried, "forgotten after a while clean")
}

// A cut that knows what the full path carried goes straight below it, not a tenth at a time.
func TestSendRate_ACutGoesBelowWhatAFullPathCarried(t *testing.T) {
	r := &sendRateState{kbps: 12000, clean: rateCleanRun, sinceCut: rateCooldown + 1}
	assert.Equal(t, 3600.0, r.step(12000, 600, pathMild, 4000))
	assert.Equal(t, 600.0, (&sendRateState{kbps: 3000}).step(12000, 600, pathMild, 100), "never below the floor")
}

// The share of the bytes a viewer counts that is the encoder's video is the simulator's wire model
// (STREAM-SIM-1b, streamsim_test.go): RTP header, layer mark and FU-A, seal and signature.
func TestVideoShare_IsTheEncodersShareOfAFragment(t *testing.T) {
	want := float64(simWireVideo) / float64(simWireRTP+media.UnitSigLen+media.SealOverhead(len(simStreamID)))
	assert.InDelta(t, want, media.VideoShareFor(len(simStreamID), simFloor), 1e-9)
	assert.Greater(t, want, 0.8)
	assert.Less(t, want, 0.9)
}

// The figure of what a full path carried does not outlive a long clean run: one report of a
// figure above the preset would otherwise hold every later climb at 0.9 of it and two percent a tick.
func TestSendRate_ForgetsWhatAFullPathCarriedAfterAWhileClean(t *testing.T) {
	r := &sendRateState{kbps: 9000, clean: rateCleanRun, sinceCut: rateCooldown + 1}
	r.kbps = r.step(12000, 600, pathHold, 50000)
	stepCap(r, rateCeilingTTL, 12000, pathClean)
	assert.Zero(t, r.carried, "forgotten after a while clean")
}
