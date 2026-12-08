package call

import (
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// STREAM-INV-4: the send rate on a path that loses 2 % of datagrams and recovers every unit by NACK
// (the lab's loss2 cells: 1080p60 rtt30, 12 Mbit/s preset). The viewer's grade (media/feedback.go
// congestionOf) counts the units asked for the first time, so a recovered loss
// still counts; 2 % and above is PathHold ("the rate stays, no climb"), 5 % and above PathMild
// ("cut by a tenth").

// grade is the viewer's grade of a window: loss only, no queue.
func grade(loss, burst, units float64, known bool) media.Congestion {
	return media.CongestionOf(loss, burst, units, known, 0, 0)
}

// lossLoop runs sendRateState against a viewer that sees `p` of the units lost the first time.
// A viewer window is 250 ms (two kept for the grade, as rxMeter.window), a rate tick 500 ms.
// startKbps is where the rate is at the first tick (the preset, or the cap a startup report left).
func lossLoop(seed int64, p float64, capKbps, startKbps float64, seconds int) (final float64, cleanRuns, ticks int) {

	rng := rand.New(rand.NewSource(seed))
	r := &sendRateState{kbps: startKbps}
	var prevUnits, prevLost float64
	run := 0
	for tick := 0; tick < seconds*2; tick++ {
		var level media.Congestion
		for w := 0; w < 2; w++ {
			pps := 100 + r.kbps/8 // 600 kbit/s: ~175 units/s as measured in the lab, 12 Mbit/s: ~1600
			n := int(pps / 4)
			lost := 0
			for i := 0; i < n; i++ {
				if rng.Float64() < p {
					lost++
				}
			}
			units, ls := float64(n)+prevUnits, float64(lost)+prevLost
			known := units >= 30
			burst := 0.0
			if n >= 30 {
				burst = float64(lost) / float64(n)
			}
			level = grade(math.Min(1, ls/units), burst, units, known)
			prevUnits, prevLost = float64(n), float64(lost)
		}
		r.kbps = r.next(capKbps, rateFloorKbps, level)
		if level == media.PathClean {
			run++
		} else {
			run = 0
		}
		if run == rateCleanRun {
			cleanRuns++
		}
		ticks++
	}
	return r.kbps, cleanRuns, ticks
}

// A path that loses 2 % but recovers it all must not pin the rate at the floor: after 60 s the
// stream should hold at least half of the preset in most seeds.
func TestSendRateLoss_TwoPercentRecoveredLossDoesNotPinTheRate(t *testing.T) {
	const capKbps = 12000
	low := 0
	for seed := int64(1); seed <= 20; seed++ {
		final, runs, _ := lossLoop(seed, 0.02, capKbps, capKbps, 60)
		if final < capKbps/2 {
			low++
		}
		t.Logf("seed %2d: final %5.0f kbit/s, windows of %d clean ticks in a row: %d", seed, final, rateCleanRun, runs)
	}
	if low > 4 { // allow a quarter of the seeds
		t.Fatalf("%d of 20 seeds ended below half of the preset after 60 s at 2%% recovered loss", low)
	}
}

// The same path after the startup report left the rate at 1.4 Mbit/s (lab: 0.9 x the viewer's
// first window, 1430 of 12000): it has to find its way back up within a minute.
func TestSendRateLoss_ClimbsBackFromAStartupCap(t *testing.T) {
	const capKbps = 12000
	low := 0
	for seed := int64(1); seed <= 20; seed++ {
		final, _, _ := lossLoop(seed, 0.02, capKbps, 1430, 60)
		if final < capKbps/4 {
			low++
		}
	}
	if low > 4 {
		t.Fatalf("%d of 20 seeds still below a quarter of the preset after 60 s from 1430 kbit/s", low)
	}
}

// rateAfterReports runs one rate tick per report of the only viewer of a 1-stream room whose
// broadcaster sends `from` kbit/s of an announced `announced`; fb.Kbps is what arrived in one
// 250 ms window (first arrivals only). It returns the rate after the last tick.
func rateAfterReports(t *testing.T, from float64, announced int, fbs ...media.Feedback) float64 {
	m := newMesh()
	nodes, _ := newRoom(t, m, 3)
	b := nodes[1]
	viewer := nodes[2].id
	b.cm.mu.Lock()
	defer b.cm.mu.Unlock()
	room := b.cm.activeRoom
	require.NotNil(t, room)
	room.localStreams["s"] = signaling.StreamAnnouncePayload{StreamID: "s", MediaType: "screen", BitrateKbps: announced}
	room.paths["s"] = map[types.PeerID]*viewerPath{viewer: {n: 1, lastSeen: b.cm.now()}}
	room.sendRate = sendRateState{kbps: from, sinceCut: rateCooldown + 1}
	now := b.cm.now()
	for _, fb := range fbs {
		room.feedback["s"] = map[types.PeerID]viewerReport{viewer: {fb: fb, viewer: viewer, at: now}}
		b.cm.rateTickLocked(room, now)
		room.sendRate.sinceCut = rateCooldown + 1 // one trouble after another: no cooldown in this test
		now = now.Add(rateInterval)
	}
	return room.sendRate.kbps
}

func rateAfterHeavy(t *testing.T, from float64, announced int, fb media.Feedback) float64 {
	return rateAfterReports(t, from, announced, fb)
}

// The lab's loss2 startup: the first report of the first second says 10 % lost and 1589 kbit/s
// arrived (the keyframe burst, the ramp of the encoder), and the rate went from the preset 12 000
// straight to 0.9 x 1589 = 1430, where the loss grade kept it for good (rate.go rateObserved).
func TestSendRateLoss_OneStartupWindowDoesNotSetTheRate(t *testing.T) {
	got := rateAfterHeavy(t, 0, 12000, media.Feedback{Level: media.PathHeavy, Loss: 0.10, DelayMs: 3, Kbps: 1589})
	require.Greater(t, got, 6000.0, "the first heavy report of a stream cut %d kbit/s to %.0f", 12000, got)
}

// The lab's clean 4K60 rep3: a viewer window in which 13.7 of the 29 Mbit/s sent arrived (a stall
// of the viewer's host, delay 2 ms, no queue) cut the rate to 12.4 and later to 2.8 Mbit/s.
func TestSendRateLoss_OneStalledWindowDoesNotSetTheRate(t *testing.T) {
	got := rateAfterHeavy(t, 29000, 35000, media.Feedback{Level: media.PathHeavy, Loss: 0.12, DelayMs: 2, Kbps: 13700})
	require.Greater(t, got, 29000*rateCutHeavy-1, "one stalled window cut 29000 kbit/s to %.0f (more than a heavy cut)", got)
}

// A narrow link is still found fast: a second heavy report in a row caps the rate at what arrived.
func TestSendRateLoss_TwoHeavyReportsInARowCapTheRateToWhatArrived(t *testing.T) {
	heavy := media.Feedback{Level: media.PathHeavy, Loss: 0.12, DelayMs: 3, Kbps: 4000}
	got := rateAfterReports(t, 12000, 12000, heavy, heavy)
	require.LessOrEqual(t, got, 0.9*4000+1, "two heavy reports of a 4 Mbit/s link left %.0f kbit/s", got)
}

// A heavy report between clean ones is not "in a row": no cap, an ordinary cut.
func TestSendRateLoss_AHeavyReportBetweenCleanOnesIsNotInARow(t *testing.T) {
	heavy := media.Feedback{Level: media.PathHeavy, Loss: 0.12, Kbps: 4000}
	clean := media.Feedback{Level: media.PathClean, Kbps: 12000}
	got := rateAfterReports(t, 12000, 12000, heavy, clean, heavy)
	require.Greater(t, got, 0.9*4000+1, "heavy, clean, heavy capped the rate at %.0f kbit/s", got)
}

// A child whose path loses 5 % to 8 % (the NACKs and the parity repair it, no queue) keeps every
// layer: the grade is "hold", not "heavy", so nothing is cut; one that loses 12 % goes down to the base.
func TestChildLayers_RecoveredLossBelowTenPercentKeepsEveryLayer(t *testing.T) {
	for _, tc := range []struct {
		loss    float64
		wantCap uint8
	}{{0.05, videolayer.All}, {0.079, videolayer.All}, {0.12, 0}} {
		c := newChildLayers()
		now := time.Unix(1000, 0)
		for i := 0; i < 40; i++ {
			now = now.Add(media.FeedbackInterval)
			c.note(media.CongestionOf(tc.loss, tc.loss, 100, true, 3, 3), true, now)
			c.step(media.PathClean, videolayer.All, now)
		}
		require.Equal(t, tc.wantCap, c.cap, "loss %.3f", tc.loss)
	}
}

// A hold between clean ticks starts the count of clean ticks again: the rate climbs only after
// rateCleanRun clean ticks in a row, never on a hold.
func TestSendRate_AHoldRestartsTheCleanRun(t *testing.T) {
	r := &sendRateState{kbps: 5000}
	for i := 0; i < rateCleanRun-1; i++ {
		r.kbps = r.next(12000, 600, pathClean)
	}
	require.Equal(t, 5000.0, r.kbps, "not climbing before the run is complete")
	r.kbps = r.next(12000, 600, pathHold)
	r.kbps = r.next(12000, 600, pathClean)
	require.Equal(t, 5000.0, r.kbps, "one clean tick after a hold climbed")
	for i := 0; i < rateCleanRun-1; i++ {
		r.kbps = r.next(12000, 600, pathClean)
	}
	require.Greater(t, r.kbps, 5000.0, "a full clean run after the hold did not climb")
}

// satLoop is lossLoop on a path whose loss depends on the rate: below satKbps the loss is lowP, at
// and above it highP, with no queue (a host that drops datagrams for want of CPU, as the lab's 1->8
// cell of 2K144: eight viewers on one machine). It returns the mean rate over the last half.
func satLoop(seed int64, lowP, highP, satKbps, capKbps, startKbps float64, seconds int) float64 {
	rng := rand.New(rand.NewSource(seed))
	r := &sendRateState{kbps: startKbps}
	var prevUnits, prevLost, sum float64
	var cnt int
	for tick := 0; tick < seconds*2; tick++ {
		var level media.Congestion
		for w := 0; w < 2; w++ {
			p := lowP
			if r.kbps >= satKbps {
				p = highP
			}
			n := int((100 + r.kbps/8) / 4)
			lost := 0
			for i := 0; i < n; i++ {
				if rng.Float64() < p {
					lost++
				}
			}
			units, ls := float64(n)+prevUnits, float64(lost)+prevLost
			level = grade(math.Min(1, ls/units), float64(lost)/float64(n), units, units >= 30)
			prevUnits, prevLost = float64(n), float64(lost)
		}
		r.kbps = r.next(capKbps, rateFloorKbps, level)
		if tick >= seconds {
			sum += r.kbps
			cnt++
		}
	}
	return sum / float64(cnt)
}

// STREAM-FIX-7c: a path that carries 20 Mbit/s and drops 6.5 % of what is sent above it (no queue,
// every unit recovered by NACK, at a price in resends) must bring the rate down to what it carries;
// at 6.5 % of thousands of units that is PathMild, not a loss to hold at.
func TestSendRateLoss_ASaturatedPathWithoutAQueueBringsTheRateDown(t *testing.T) {
	high := 0
	for seed := int64(1); seed <= 20; seed++ {
		mean := satLoop(seed, 0.02, 0.065, 20000, 35000, 30000, 90)
		t.Logf("seed %2d: mean of the last 45 s %5.0f kbit/s", seed, mean)
		if mean > 24000 {
			high++
		}
	}
	if high > 2 {
		t.Fatalf("%d of 20 seeds held the rate above 24 Mbit/s on a path that drops 6.5 %% above 20", high)
	}
}

// The other side of it, as STREAM-INV-4 left it: the same 2 % below the limit keeps the rate at the
// preset of 12 Mbit/s (the cap), the rate never being cut by noise.
func TestSendRateLoss_TwoPercentStillHoldsThePresetOfThe1080p60Cell(t *testing.T) {
	low := 0
	for seed := int64(1); seed <= 20; seed++ {
		if mean := satLoop(seed, 0.02, 0.02, 1e9, 12000, 12000, 90); mean < 11000 {
			low++
		}
	}
	if low > 1 {
		t.Fatalf("%d of 20 seeds fell below 11 Mbit/s at 2 %% loss", low)
	}
}

// A path that loses 3 % without a queue (the lab's loss2 rep that stuck at 5.4 of 12 Mbit/s for
// three minutes) must climb back: 3 % is below the hold band, so four clean ticks come in time.
func TestSendRateLoss_ThreePercentRecoveredLossClimbsFromHalfThePreset(t *testing.T) {
	low := 0
	for seed := int64(1); seed <= 20; seed++ {
		if f, _, _ := lossLoop(seed, 0.03, 12000, 5400, 90); f < 9000 {
			low++
		}
	}
	if low > 2 {
		t.Fatalf("%d of 20 seeds stayed below 9 Mbit/s after 90 s at 3 %% loss from 5.4", low)
	}
}

// The same path with a milder host: 3.5 % lost above 20 Mbit/s. Not a cut, but no climb either:
// thousands of units say it is real, and the stream must not walk up to the cap of 35 Mbit/s.
func TestSendRateLoss_ThreeAndAHalfPercentOnManyUnitsDoesNotClimbToTheCap(t *testing.T) {
	high := 0
	for seed := int64(1); seed <= 20; seed++ {
		if mean := satLoop(seed, 0.02, 0.035, 20000, 35000, 18000, 90); mean > 26000 {
			high++
		}
	}
	if high > 2 {
		t.Fatalf("%d of 20 seeds climbed above 26 Mbit/s on a path that loses 3.5 %% above 20", high)
	}
}

// CC-2a-lite. What arrived is counted in fragment bytes (headers, seal, signature); the encoder's
// rate is video. Nine tenths of what arrived set as the encoder's rate was ~1.04 of what the path
// carried once the headers were back on: the queue never drained. The cap is the video share of it.
func TestSendRateLoss_TheCapIsTheVideoOfWhatArrived(t *testing.T) {
	heavy := media.Feedback{Level: media.PathHeavy, Loss: 0.12, DelayMs: 3, Kbps: 4000}
	got := rateAfterReports(t, 12000, 12000, heavy, heavy)
	require.Less(t, got, 0.9*4000*0.9, "two heavy reports of a 4 Mbit/s path left %.0f kbit/s", got)
	require.Greater(t, got, 0.9*4000*0.8)
}

// A viewer's path that holds a queue at what arrives (the 0.8x cell: hold, 85 ms above its lowest
// delay, 3 Mbit/s arriving) is full: the rate goes below what it carried, not parked on it.
func TestSendRateLoss_AFullPathIsNotProbedAtItsCapacity(t *testing.T) {
	full := media.Feedback{Level: media.PathHold, DelayMs: 85, Kbps: 3000}
	got := rateAfterReports(t, 3400, 12000, full)
	require.Less(t, got, 0.9*3000*0.9, "a full path at 3 Mbit/s left %.0f kbit/s", got)
	require.Greater(t, got, 0.9*3000*0.8)
}

// A hold from loss alone, no queue, is not a full path: the rate stays (STREAM-INV-4).
func TestSendRateLoss_AHoldWithoutAQueueKeepsTheRate(t *testing.T) {
	lossy := media.Feedback{Level: media.PathHold, Loss: 0.03, DelayMs: 5, Kbps: 3000}
	require.Equal(t, 3400.0, rateAfterReports(t, 3400, 12000, lossy))
}

// rateWithViewers runs rate ticks of a broadcaster with three viewers whose reports at each tick
// are fb(tick, viewer) and returns the rate after them.
func rateWithViewers(t *testing.T, ticks int, fb func(tick, viewer int) media.Feedback) float64 {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b := nodes[1]
	b.cm.mu.Lock()
	defer b.cm.mu.Unlock()
	room := b.cm.activeRoom
	require.NotNil(t, room)
	room.localStreams["s"] = signaling.StreamAnnouncePayload{StreamID: "s", MediaType: "screen", BitrateKbps: 12000}
	room.sendRate = sendRateState{kbps: 12000, sinceCut: rateCooldown + 1}
	viewers := []types.PeerID{{1}, {2}, {3}}
	now := b.cm.now()
	for tick := range ticks {
		reps := make(map[types.PeerID]viewerReport, len(viewers))
		for i, v := range viewers {
			reps[v] = viewerReport{fb: fb(tick, i), viewer: v, at: now}
		}
		room.feedback["s"] = reps
		b.cm.rateTickLocked(room, now)
		now = now.Add(rateInterval)
	}
	return room.sendRate.kbps
}

// A liar that says its path is full with nothing arriving, next to two viewers whose paths queue
// at every keyframe (a hold with a queue one tick in four, what the stream sends arriving): the
// others are never free of a queue, so the liar is not found apart; its figure alone must not set
// the rate (CC-2a-lite self-check: it held the stream at the floor for as long as it lied).
func TestSendRateLoss_OneViewersFigureOfAFullPathDoesNotSetTheRate(t *testing.T) {
	got := rateWithViewers(t, 40, func(tick, viewer int) media.Feedback {
		switch {
		case viewer == 0:
			return media.Feedback{Level: media.PathHold, DelayMs: 45, Kbps: 1}
		case tick%4 == 0:
			return media.Feedback{Level: media.PathHold, DelayMs: 45, Kbps: 14000}
		}
		return media.Feedback{Level: media.PathClean, DelayMs: 5, Kbps: 14000}
	})
	require.Greater(t, got, 0.85*12000, "the liar held the rate at %.0f kbit/s", got)
}
