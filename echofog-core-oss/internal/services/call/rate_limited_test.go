package call

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// CALL-RELAY-2a. A screen that stands still makes the encoder produce far less than the rate it
// may use. What arrives at a viewer is then what was sent, not what the path carries; taken as the
// path's figure it brought the rate to nine tenths of itself again and again, down to the floor
// (a live stream through a relay: 604 kbit/s until it was stopped).

// rateRig drives rateTickLocked for one stream with one viewer.
type rateRig struct {
	t       *testing.T
	cm      *CallManager
	room    *ActiveRoomState
	now     time.Time
	offered uint64 // video bytes the encoder has produced
	viewer  types.PeerID
}

const rigPreset = 12000

func newRateRig(t *testing.T) *rateRig {
	cm, room := pressureRoom(t)
	t.Cleanup(cm.mu.Unlock)
	ann := room.localStreams["s"]
	ann.BitrateKbps = rigPreset
	room.localStreams["s"] = ann
	rg := &rateRig{t: t, cm: cm, room: room, now: time.Now().Add(time.Hour), viewer: types.PeerID{7}}
	room.offered = func() uint64 { return rg.offered }
	room.pressure = func() (uint64, int) { return 0, 0 }
	return rg
}

// arrives is what a viewer counts (media bytes with their headers) when the path delivers this
// much of the encoder's video, kbit/s.
func (rg *rateRig) arrives(videoKbps float64) int {
	return int(videoKbps / rg.room.Dispatcher.VideoShare("s"))
}

// tick is one rate tick: the encoder produced sent kbit/s since the tick before, the viewer
// reports fb. It returns the rate after it.
func (rg *rateRig) tick(sent float64, fb media.Feedback) float64 {
	rg.offered += uint64(sent * 1000 / 8 * rateInterval.Seconds())
	rg.room.feedback["s"] = map[types.PeerID]viewerReport{rg.viewer: {fb: fb, viewer: rg.viewer, at: rg.now}}
	rg.cm.rateTickLocked(rg.room, rg.now)
	rg.cm.pending = nil
	rg.now = rg.now.Add(rateInterval)
	return rg.room.sendRate.kbps
}

func (rg *rateRig) clean(sent float64) float64 {
	return rg.tick(sent, media.Feedback{Level: media.PathClean, Kbps: rg.arrives(sent), DelayMs: 5})
}

// The live case: a first cut for a real queue while the encoder filled the rate, then a still
// screen whose few hundred kbit/s arrive whole, with a late burst now and then.
func TestSendRate_AStillScreenDoesNotDragTheRateToTheFloor(t *testing.T) {
	rg := newRateRig(t)
	for range 6 {
		rg.clean(11000)
	}
	var afterCut float64
	for range 4 {
		afterCut = rg.tick(11000, media.Feedback{Level: media.PathHold, Kbps: rg.arrives(6400), DelayMs: 186})
	}
	require.Less(t, afterCut, 6500.0, "a full path holds the rate below what it carried")
	require.Greater(t, afterCut, 4000.0)

	rate := afterCut
	for i := range 60 {
		const still = 600
		if i%6 == 5 {
			rate = rg.tick(still, media.Feedback{Level: media.PathHold, Kbps: rg.arrives(still), DelayMs: 100})
		} else {
			rate = rg.clean(still)
		}
	}
	assert.GreaterOrEqual(t, rate, 0.9*afterCut, "30 s of a still screen")
}

// A few late units of a still screen are no reason to lower a rate it does not use.
func TestSendRate_LateUnitsOfAStillScreenDoNotCut(t *testing.T) {
	rg := newRateRig(t)
	for range 6 { // the encoder's output is known after a few ticks
		rg.clean(400)
	}
	rate := 0.0
	for i := range 40 {
		if i%2 == 1 {
			rate = rg.tick(400, media.Feedback{Level: media.PathMild, Kbps: rg.arrives(380), Loss: 0.09, DelayMs: 5})
		} else {
			rate = rg.clean(400)
		}
	}
	assert.Equal(t, float64(rigPreset), rate)
	assert.Zero(t, rg.room.sendRate.ceiling, "a rate the encoder did not fill marks no limit of the link")
}

// What does not fill the rate still tells of a path that carries less than it is sent.
func TestSendRate_APathCarryingLessThanSentCutsUnderTheRate(t *testing.T) {
	rg := newRateRig(t)
	rg.clean(5000)
	rate := 0.0
	for range 12 {
		rate = rg.tick(5000, media.Feedback{Level: media.PathHeavy, Kbps: rg.arrives(2000), DelayMs: 300})
	}
	assert.LessOrEqual(t, rate, 0.9*2000+1)
}

// A queue that grows is the path's, however little the encoder produces.
func TestSendRate_AGrowingQueueCutsAStillScreenToo(t *testing.T) {
	rg := newRateRig(t)
	rg.clean(900)
	rate := 0.0
	for range 12 {
		rate = rg.tick(900, media.Feedback{Level: media.PathMild, Kbps: rg.arrives(850), DelayMs: 150})
	}
	assert.Less(t, rate, float64(rigPreset)*0.8)
}

// With nothing set on the room, what the encoder produced is what the dispatcher was given.
func TestRateOffered_DefaultReadsTheDispatcher(t *testing.T) {
	cm, room := pressureRoom(t)
	defer cm.mu.Unlock()
	require.Nil(t, room.offered)
	packet := make([]byte, 900)
	packet[0], packet[1] = 0x80, 96
	for range 3 {
		require.NoError(t, room.Dispatcher.BroadcastLocalVideo("s", packet))
	}
	assert.Equal(t, uint64(2700), room.offeredBytes())
}
