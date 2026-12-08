package call

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// CALL-RELAY-2a. After a cut that told nothing of the link (late units, a queue of a moment while
// the screen stood still) the rate climbed six and then two percent a tick: from the floor to
// 8 Mbit/s took most of a minute of an entirely clean path.

const recoverWithin = 20 // rate ticks: ten seconds

// ticksTo feeds a clean path with an encoder that fills the rate until it reaches want.
func ticksTo(rg *rateRig, want float64) (int, float64) {
	rate := rg.room.sendRate.kbps
	for i := 1; i <= 4*recoverWithin; i++ {
		rate = rg.clean(rate)
		if rate >= want {
			return i, rate
		}
	}
	return math.MaxInt, rate
}

// Late units while the encoder filled the rate, with no queue: cut after cut, down to the floor.
func TestSendRate_RecoversFastFromCutsForLateUnits(t *testing.T) {
	rg := newRateRig(t)
	rate := rg.clean(rigPreset)
	for i := 0; i < 400 && rate > 700; i++ {
		rate = rg.tick(rate, media.Feedback{Level: media.PathMild, Kbps: rg.arrives(0.93 * rate), Loss: 0.07, DelayMs: 5})
	}
	require.LessOrEqual(t, rate, 700.0)
	n, rate := ticksTo(rg, 8000)
	assert.LessOrEqual(t, n, recoverWithin, "ticks of a clean path from the floor to 8 Mbit/s (at %.0f)", rate)
}

// A queue of a moment while the screen stood still cuts; when the screen moves again and the path
// is clean, the rate is back within seconds.
func TestSendRate_RecoversFastAfterAStallOfAStillScreen(t *testing.T) {
	rg := newRateRig(t)
	for range 6 {
		rg.clean(600)
	}
	rate := rigPreset + 0.0
	for i := 0; i < 400 && rate > 700; i++ {
		if i%3 == 2 {
			rate = rg.clean(600)
		} else {
			rate = rg.tick(600, media.Feedback{Level: media.PathHeavy, Kbps: rg.arrives(590), Loss: 0.12, DelayMs: 100})
		}
	}
	require.LessOrEqual(t, rate, 700.0)
	n, rate := ticksTo(rg, 8000)
	assert.LessOrEqual(t, n, recoverWithin, "ticks of a clean path from the floor to 8 Mbit/s (at %.0f)", rate)
}

// fluidPath is a link that carries capKbps of video: with a queue it delays what it cannot carry
// yet (a modem, Wi-Fi), without one it drops it (a policer). A viewer reports each tick what the
// tick before did.
type fluidPath struct {
	capKbps  float64
	policer  bool
	queueMs  float64
	lastQ    int
	previous media.Feedback
}

func (p *fluidPath) step(rg *rateRig, rate float64) media.Feedback {
	const tickMs, maxQueueMs = 500.0, 1000.0
	out := p.previous
	fb := media.Feedback{}
	units := rate * 125 * tickMs / 1000 / 1100
	delivered := rate
	if p.policer {
		delivered = min(rate, p.capKbps)
		fb.Loss = (rate - delivered) / rate
		fb.Level = media.CongestionOf(fb.Loss, fb.Loss, units, units >= 30, 0, 0)
	} else {
		backlog := p.queueMs*p.capKbps/1000 + rate*tickMs/1000 // kbit
		delivered = min(backlog/(tickMs/1000), p.capKbps)
		p.queueMs = min(max(0, (backlog-delivered*tickMs/1000)/p.capKbps*1000), maxQueueMs)
		fb.DelayMs = int(p.queueMs)
		fb.Level = media.CongestionOf(0, 0, units, units >= 30, fb.DelayMs, p.lastQ)
		p.lastQ = fb.DelayMs
	}
	fb.Kbps = rg.arrives(delivered)
	p.previous = fb
	if out.Kbps == 0 {
		out = media.Feedback{Kbps: rg.arrives(delivered)}
	}
	return out
}

// The fast climb must not saw: after a false cut the rate goes up into a link that carries 9 Mbit/s
// of the 12 of the preset, finds it and stays near it.
func TestSendRate_ClimbingIntoARealLimitDoesNotSaw(t *testing.T) {
	for _, policer := range []bool{false, true} {
		name := "queue"
		if policer {
			name = "policer"
		}
		t.Run(name, func(t *testing.T) {
			rg := newRateRig(t)
			rate := rg.clean(rigPreset)
			for i := 0; i < 400 && rate > 700; i++ {
				rate = rg.tick(rate, media.Feedback{Level: media.PathMild, Kbps: rg.arrives(0.93 * rate), Loss: 0.07, DelayMs: 5})
			}
			path := &fluidPath{capKbps: 9000, policer: policer}
			var cuts, ticks, over int
			var sum, low float64 = 0, math.Inf(1)
			prev := rate
			for i := range 240 { // two minutes
				rate = rg.tick(rate, path.step(rg, rate))
				if i >= 60 {
					ticks++
					sum += rate
					low = min(low, rate)
					if rate < prev {
						cuts++
					}
					if rate > 1.1*path.capKbps {
						over++
					}
				}
				prev = rate
			}
			mean := sum / float64(ticks)
			t.Logf("last 90 s: mean %.0f kbit/s, lowest %.0f, %d cuts, %d ticks over 110 %% of the link", mean, low, cuts, over)
			assert.GreaterOrEqual(t, mean, 0.7*path.capKbps, "mean rate")
			assert.GreaterOrEqual(t, low, 0.5*path.capKbps, "lowest rate")
			assert.LessOrEqual(t, cuts, 12, "cuts in 90 s")
			assert.LessOrEqual(t, over, 9, "ticks of 180 far over the link")
		})
	}
}
