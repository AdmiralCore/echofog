package call

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// E30-FEC-1c. The broadcaster chooses the parity share of its stream by what its viewers did not get the first time,
// and takes the room the parity needs out of the encoder's bitrate.

type bitrateLog struct{ bps []uint64 }

func (e *bitrateLog) SetBitrate(bps uint64) { e.bps = append(e.bps, bps) }
func (e *bitrateLog) RequestKeyframe()      {}

// shareRig is a rateRig whose encoder's bitrate is seen.
type shareRig struct {
	*rateRig
	enc *bitrateLog
}

func newShareRig(t *testing.T) shareRig {
	rg := shareRig{newRateRig(t), &bitrateLog{}}
	rg.cm.encoders[captureRole(rg.room.localStreams["s"].MediaType)] = rg.enc
	return rg
}

// run is one rate tick with these viewers' reports; the encoder fills the preset. It returns the stream's share.
func (rg shareRig) run(reports ...viewerReport) float64 {
	rg.offered += uint64(rigPreset * 1000 / 8 * rateInterval.Seconds())
	m := map[types.PeerID]viewerReport{}
	for _, r := range reports {
		r.at = rg.now
		m[r.viewer] = r
	}
	rg.room.feedback["s"] = m
	rg.cm.rateTickLocked(rg.room, rg.now)
	for _, f := range rg.cm.pending {
		f()
	}
	rg.cm.pending = nil
	rg.now = rg.now.Add(rateInterval)
	return rg.room.Dispatcher.ParityShare("s")
}

func (rg shareRig) report(viewer byte, firstLoss float64, delayMs int) viewerReport {
	return viewerReport{viewer: types.PeerID{viewer}, fb: media.Feedback{Level: media.PathClean, Kbps: rg.arrives(rigPreset), FirstLoss: firstLoss, DelayMs: delayMs}}
}

// kbps is what the encoder was given last.
func (rg shareRig) kbps(t *testing.T) float64 {
	require.NotEmpty(t, rg.enc.bps)
	return float64(rg.enc.bps[len(rg.enc.bps)-1]) / 1000
}

func TestParityShare_FollowsTheFirstLoss(t *testing.T) {
	for loss, want := range map[float64]float64{0: 0, 0.001: 0, 0.002: 0.05, 0.006: 0.05, 0.007: 0.10, 0.014: 0.10, 0.015: 0.20, 0.5: 0.20} {
		rg := newShareRig(t)
		rg.run(rg.report(7, loss, 5))
		assert.InDelta(t, want, rg.run(rg.report(7, loss, 5)), 1e-9, "first loss %v", loss)
	}
}

func TestParityShare_ACleanPathGetsNone(t *testing.T) {
	rg := newShareRig(t)
	for range 8 {
		require.Zero(t, rg.run(rg.report(7, 0, 5)))
	}
	assert.InDelta(t, rigPreset, rg.kbps(t), 1, "never above the preset")
}

// Up at once, down a step after five seconds below it.
func TestParityShare_ComesDownAStepAfterFiveSeconds(t *testing.T) {
	rg := newShareRig(t)
	rg.run(rg.report(7, 0, 5))
	require.InDelta(t, 0.20, rg.run(rg.report(7, 0.02, 5)), 1e-9)
	assert.InDelta(t, rigPreset*1.10/1.20, rg.kbps(t), 1, "the parity's room comes out of the encoder's bitrate")
	hold := int(fecShareHold / rateInterval)
	for _, step := range []float64{0.20, 0.10, 0.05} {
		for i := range hold {
			require.InDelta(t, step, rg.run(rg.report(7, 0, 5)), 1e-9, "tick %d below %v", i, step)
		}
	}
	assert.Zero(t, rg.run(rg.report(7, 0, 5)))
}

// A loss that comes back before the five seconds are over starts them again.
func TestParityShare_TheFiveSecondsStartAgain(t *testing.T) {
	rg := newShareRig(t)
	rg.run(rg.report(7, 0.02, 5))
	for range 8 {
		rg.run(rg.report(7, 0, 5))
	}
	rg.run(rg.report(7, 0.02, 5))
	for range 8 {
		require.InDelta(t, 0.20, rg.run(rg.report(7, 0, 5)), 1e-9)
	}
}

// The worst viewer decides, but not one found weak while another reports.
func TestParityShare_AWeakViewerDoesNotCount(t *testing.T) {
	rg := newShareRig(t)
	rg.run(rg.report(7, 0, 5), rg.report(8, 0, 5))
	assert.InDelta(t, 0.20, rg.run(rg.report(7, 0.003, 5), rg.report(8, 0.03, 5)), 1e-9, "the worst viewer")

	rg = newShareRig(t)
	rg.run(rg.report(7, 0, 5), rg.report(8, 0, 5))
	weaken := func() {
		p := rg.room.paths["s"][types.PeerID{8}]
		p.weak, p.lastHeavy = true, rg.now
	}
	for range 3 {
		weaken()
		assert.InDelta(t, 0.05, rg.run(rg.report(7, 0.003, 5), rg.report(8, 0.03, 5)), 1e-9)
	}
	// alone, it is the stream's viewer
	for range 4 {
		weaken()
		rg.run(rg.report(8, 0.03, 5))
	}
	weaken()
	assert.InDelta(t, 0.20, rg.run(rg.report(8, 0.03, 5)), 1e-9)
}

// While a viewer's queue grows the share is not raised: more parity would only fill it.
func TestParityShare_NotRaisedWhileTheQueueGrows(t *testing.T) {
	rg := newShareRig(t)
	rg.run(rg.report(7, 0, 5))
	for i := range 4 {
		require.Zero(t, rg.run(rg.report(7, 0.02, 60+30*i)), "tick %d", i)
	}
	assert.InDelta(t, 0.20, rg.run(rg.report(7, 0.02, 150)), 1e-9, "it stopped growing")
}

// A rate the path set, not the preset, moves with the share so that what goes on the path stays the same.
func TestParityShare_ARateUnderThePresetKeepsWhatGoesOnThePath(t *testing.T) {
	rg := newShareRig(t)
	for range 4 {
		rg.run(rg.report(7, 0, 5))
	}
	heavy := rg.report(7, 0, 5)
	heavy.fb.Level = media.PathHeavy
	rg.run(heavy)
	before := rg.kbps(t)
	require.Less(t, before, rigPreset*0.8)
	hold := rg.report(7, 0.02, 5)
	hold.fb.Level = media.PathHold
	require.InDelta(t, 0.20, rg.run(hold), 1e-9)
	assert.InDelta(t, before/1.2, rg.kbps(t), 1)
}

// Nor while the node's own queue is behind.
func TestParityShare_NotRaisedWhileTheOwnQueueIsBehind(t *testing.T) {
	rg := newShareRig(t)
	delay := 60 * time.Millisecond
	rg.room.queueDelay = func() time.Duration { return delay }
	for i := range 3 {
		require.Zero(t, rg.run(rg.report(7, 0.02, 5)), "tick %d", i)
	}
	delay = 0
	assert.InDelta(t, 0.20, rg.run(rg.report(7, 0.02, 5)), 1e-9)
}

// What the rate control remembers of the path is video too: it moves with the rate.
func TestParityShare_TheRatesMemoryMovesAlong(t *testing.T) {
	r := &sendRateState{kbps: 6000, ceiling: 9600, carried: 7200, from: 10800, probeFrom: 4800}
	r.reparity(fecRoom{factor: 1.2, cap: 12000}, fecRoom{factor: 1, cap: 11000}, 600)
	assert.InDelta(t, 5000, r.kbps, 1e-6)
	assert.InDelta(t, 8000, r.ceiling, 1e-6)
	assert.InDelta(t, 6000, r.carried, 1e-6)
	assert.InDelta(t, 9000, r.from, 1e-6)
	assert.InDelta(t, 4000, r.probeFrom, 1e-6)
}

// An encoder at its preset's cap gets the new cap the tick the share moves, down as well as up.
func TestParityShare_AtTheCapTheEncoderGetsTheNewCapAtOnce(t *testing.T) {
	less, more := fecRoom{factor: 1.1 / 1.2, cap: 11000}, fecRoom{factor: 1, cap: 12000}
	r := sendRateState{kbps: less.cap}
	r.reparity(less, more, 600)
	assert.Equal(t, more.cap, r.kbps, "the parity went down")
	r.reparity(more, less, 600)
	assert.Equal(t, less.cap, r.kbps, "the parity went up")
}
