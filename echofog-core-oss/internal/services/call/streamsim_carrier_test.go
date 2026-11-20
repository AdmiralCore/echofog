package call

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// STREAM-SIM-1c: the carrier of every copy (simCarrier) and the room's pressure seam. Checks of the
// model; the comparison with STREAM-LOAD-2-final is TestStreamSim_Load2Carrier (-streamsim).

// A steady stream sets the floor; a burst on top of it waits in the queue and leaves at 1.25 x the
// offered rate after the first dozen datagrams, and what does not fit the queue is dropped.
func TestStreamSim_CarrierPacesABurstAndDropsTheOverflow(t *testing.T) {
	c := &simCarrier{}
	const size = 1324
	now := int64(0)
	for ; now < 2_000_000; now += 1000 { // 1324 bytes a millisecond: 1.324 MB/s offered
		_, ok := c.depart(now, size)
		require.True(t, ok)
	}
	offered := c.rate
	assert.InDelta(t, 1_324_000*float64(size-simCarrierOuter)/size, offered, 0.02*offered, "the offered rate counts what mux hands over")

	var deps []int64
	drops := 0
	for range 200 {
		at, ok := c.depart(now, size)
		if !ok {
			drops++
			continue
		}
		deps = append(deps, at)
	}
	assert.LessOrEqual(t, len(deps), simCarrierQueue, "the queue holds at most quicx's and quic-go's datagrams")
	assert.Equal(t, 200-len(deps), drops)
	assert.Positive(t, drops)
	assert.True(t, slices.IsSorted(deps), "first in, first out")

	// past the burst the queue drains at the floor's pace
	span := float64(deps[len(deps)-1] - deps[0])
	want := float64(len(deps))*size - simFloorBurst
	got := span / 1e6 * simFloorHeadroom * offered
	assert.InDelta(t, want, got, 0.1*want, "drained at 1.25 x the offered rate")
}

// The stand's wiring: the carrier never blocks the outbox (quicx SendDatagram drops instead), so
// the rate control's own queue stays clean while the carrier and the tbf drop (STREAM-LOAD-2-final:
// ob_dropped 0 in all six 0.8x runs). CarrierPressure is the counterfactual: the carrier's drops are
// the room's.
func TestStreamSim_CarrierPressureWiring(t *testing.T) {
	rig := newSimRig(t)
	sc := simLoad2Cell1080(t, 1)
	sc.Seconds, sc.Changes, sc.ReleaseAtS = 40, nil, 0
	sc.Carrier = true
	r := runSim(rig, sc)
	assert.Zero(t, r.QueueDrops, "the stand's outbox never sees the carrier")
	assert.Positive(t, r.CarrierDrops+r.egressDrops(), "the limit drops somewhere")

	sc.CarrierPressure = true
	r = runSim(rig, sc)
	assert.Positive(t, r.QueueDrops, "the counterfactual: the carrier's drops reach the rate control")
	assert.Equal(t, uint64(r.CarrierDropsOut), r.QueueDrops, "the broadcaster's own carriers only")

	rig.cm.mu.Lock()
	assert.Nil(t, rig.cm.activeRoom.pressure, "the run leaves the room as it found it")
	rig.cm.mu.Unlock()
}

func TestStreamSim_CarrierSameSeedSameRun(t *testing.T) {
	rig := newSimRig(t)
	sc := simLoad2Cell4K(t, 3)
	sc.Seconds, sc.Carrier = 40, true
	a, b := runSim(rig, sc), runSim(rig, sc)
	assert.Equal(t, a.Rates, b.Rates)
	assert.Equal(t, a.CarrierDrops, b.CarrierDrops)
}
