package call

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// The age of the room's own send queue grades the path: from 50 ms the rate holds, from 150 ms it goes down a
// little, from 400 ms it is cut hard (drops come much later than the delay a viewer feels).
func TestRateReg_TheOwnQueueDelayGradesThePath(t *testing.T) {
	for _, c := range []struct {
		delay time.Duration
		want  float64 // after the second tick, from a preset of 10 000
	}{
		{0, 10000}, {40 * time.Millisecond, 10000}, {60 * time.Millisecond, 10000},
		{200 * time.Millisecond, 9000}, {500 * time.Millisecond, 7500},
	} {
		cm, room := pressureRoom(t)
		room.pressure = func() (uint64, int) { return 0, 0 }
		var delay time.Duration
		room.queueDelay = func() time.Duration { return delay }
		now := time.Now().Add(time.Hour)
		cm.rateTickLocked(room, now)
		room.sendRate.sinceCut = rateCooldown + 1 // no cut lately: this one is not held back
		delay = c.delay
		cm.rateTickLocked(room, now.Add(rateInterval))
		cm.pending = nil
		assert.Equal(t, c.want, room.sendRate.kbps, "queue delay %v", c.delay)
		cm.mu.Unlock()
	}
}

// A queue of 50 ms holds: the rate does not climb while it stands.
func TestRateReg_AQueueDelayOfFiftyHoldsTheClimb(t *testing.T) {
	cm, room := pressureRoom(t)
	defer cm.mu.Unlock()
	room.pressure = func() (uint64, int) { return 0, 0 }
	delay := time.Duration(0)
	room.queueDelay = func() time.Duration { return delay }
	now := time.Now().Add(time.Hour)
	cm.rateTickLocked(room, now)
	room.sendRate.kbps = 5000
	delay = 60 * time.Millisecond
	for i := 1; i <= 10; i++ {
		cm.rateTickLocked(room, now.Add(time.Duration(i)*rateInterval))
	}
	cm.pending = nil
	assert.Equal(t, 5000.0, room.sendRate.kbps)
}

// A stall left the rate far below what ran before, and the path is clean again: the rate is probed back at once,
// not climbed two percent a tick under a figure the stall left behind.
func TestRateReg_AfterAStallTheRateIsProbedBackFast(t *testing.T) {
	r := &sendRateState{kbps: 800, from: 12000, ceiling: 12000, carried: 1500, stalled: true, sinceCut: rateCooldown + 1}
	ticks := 0
	for r.kbps < 0.95*12000 && ticks < 40 {
		r.kbps = r.step(12000, 600, pathClean, 0)
		ticks++
	}
	assert.LessOrEqual(t, ticks, 10, "ten ticks of rateInterval are five seconds")
}

// A probe that runs into the line again waits longer before the next one: no saw on a link that really is narrow.
func TestRateReg_AFailedProbeWaitsLonger(t *testing.T) {
	r := &sendRateState{kbps: 800, from: 12000, stalled: true, sinceCut: rateCooldown + 1}
	probeAt := func() int {
		n := 0
		for before := r.kbps; r.kbps <= before*1.3 && n < 200; n++ {
			before = r.kbps
			r.kbps = r.step(12000, 600, pathClean, 0)
		}
		return n
	}
	first := probeAt()
	for i := 0; i < 3; i++ {
		r.kbps = r.step(12000, 600, pathHeavy, 0)
		r.sinceCut = rateCooldown + 1
	}
	r.kbps, r.from, r.stalled = 800, 12000, true
	assert.Greater(t, probeAt(), first, "the second probe waits longer than the first")
}

// A viewer's delay that grows tick after tick holds the climb before any grade says the path is full.
func TestRateReg_AGrowingViewerDelayHoldsTheClimb(t *testing.T) {
	run := func(delay func(i int) int) float64 {
		rg := newRateRig(t)
		for range 3 {
			rg.clean(5000)
		}
		rg.room.sendRate.kbps, rg.room.sendRate.sinceCut = 5000, rateCooldown+1
		var rate float64
		for i := range 8 {
			rate = rg.tick(5000, media.Feedback{Level: media.PathClean, Kbps: rg.arrives(5000), DelayMs: delay(i)})
		}
		return rate
	}
	steady := run(func(int) int { return 5 })
	growing := run(func(i int) int { return rateFullMs + 20*i })
	assert.Greater(t, steady, 5000.0, "a steady delay climbs")
	assert.Less(t, growing, steady, "a growing delay holds the climb")
	assert.LessOrEqual(t, growing, 5000.0*1.2, "and holds it early")
}

// SIM: three seconds of queue on a channel that is free again after them. What the broadcaster sends, the encoder's rate
// and the parity on it, comes back to 95 % of the preset within five seconds in 19 of 20 runs (STREAM-REG-1; before:
// 18-46 s). Parity counts as bandwidth in use (E30-FEC-1c-NORM): the losses of the queue raise the share, which holds
// the encoder under its preset until the share has come down, a step each fecShareHold; the encoder is back that much
// later at most.
func TestRateRegSim_QueueThenFreeChannelRecoversFast(t *testing.T) {
	rig := newSimRig(t)
	encoderBy := 5 + float64(len(fecShares)-1)*fecShareHold.Seconds()
	sent, encoder, shared, worstSent, worstEncoder := 0, 0, 0, 0.0, 0.0
	for seed := int64(1); seed <= 20; seed++ {
		sc := simStandQueueFree(seed)
		sc.FirstLoss = true
		r := runSim(rig, sc)
		if r.RecoverSentS >= 0 && r.RecoverSentS <= 5 {
			sent++
		}
		if r.RecoverRateS >= 0 && r.RecoverRateS <= encoderBy {
			encoder++
		}
		if r.ShareMax == fecShares[len(fecShares)-1] {
			shared++
		}
		worstSent, worstEncoder = max(worstSent, r.RecoverSentS), max(worstEncoder, r.RecoverRateS)
	}
	assert.GreaterOrEqual(t, sent, 19, "sent 95 %% of the preset within 5 s in %d of 20 runs, worst %.1f s", sent, worstSent)
	assert.GreaterOrEqual(t, encoder, 19, "the encoder was back within %.0f s in %d of 20 runs, worst %.1f s", encoderBy, encoder, worstEncoder)
	assert.GreaterOrEqual(t, shared, 19, "the queue's losses raised the share to the most in %d of 20 runs", shared)
	t.Logf("worst of 20: sent %.1f s, encoder %.1f s", worstSent, worstEncoder)
}

// A probe that meets trouble goes back at once to the rate that held before it and ends.
func TestRateReg_AProbeThatMeetsTroubleGoesBack(t *testing.T) {
	r := &sendRateState{kbps: 800, from: 12000, stalled: true, sinceCut: rateCooldown + 1}
	r.kbps = r.step(12000, 600, pathClean, 0)
	assert.Greater(t, r.kbps, 2000.0, "the probe jumps")
	r.kbps = r.step(12000, 600, pathMild, 0)
	assert.Equal(t, 800.0, r.kbps, "back to what held")
	assert.False(t, r.stalled, "no more probing until another stall")
	for range 10 {
		before := r.kbps
		r.kbps = r.step(12000, 600, pathClean, 0)
		assert.LessOrEqual(t, r.kbps, before*rateRecover*1.001, "only the careful climb after it")
	}
}

// Without a stall seen, a rate far below what ran before is not probed: a narrow link looks no different there.
func TestRateReg_NoProbeWithoutAStall(t *testing.T) {
	r := &sendRateState{kbps: 800, from: 12000, sinceCut: rateCooldown + 1}
	for range 3 {
		r.kbps = r.step(12000, 600, pathClean, 0)
	}
	assert.Less(t, r.kbps, 1800.0)
}

// Cells of the sweep with a link that stays at half the stream: nothing stalled there, so nothing may be probed.
// The first probe of E30-REG-1 (any rate far below the one the cuts began at, no way back at the first trouble) sat
// above such a link and turned these cells red.
func TestRateRegSim_NarrowLinkIsNotProbed(t *testing.T) {
	cells := []string{"1to1 loss0.0 lim0.5 police=true lag0"}
	found := 0
	for _, sc := range simSweepScenarios(60) {
		if !slices.Contains(cells, sc.Name) {
			continue
		}
		found++
		r := runSim(newSimRig(t), sc)
		t.Logf("%s | %s", sc.Name, r.row())
		assert.Empty(t, simJudge(sc, r), "%s | %s", sc.Name, r.row())
	}
	assert.Equal(t, len(cells), found, "a cell of the sweep was renamed")
}
