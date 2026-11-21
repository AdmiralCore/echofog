package call

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// pressureRoom is a broadcaster's room with one local stream of a 10 000 kbit/s preset, for
// rateTickLocked; it returns the manager locked, the caller unlocks.
func pressureRoom(t *testing.T) (*CallManager, *ActiveRoomState) {
	t.Helper()
	nodes, _ := newRoom(t, newMesh(), 1)
	cm := nodes[0].cm
	cm.mu.Lock()
	room := cm.activeRoom
	require.NotNil(t, room)
	require.NotNil(t, room.Dispatcher)
	require.NotNil(t, room.Bridge)
	room.localStreams = map[string]signaling.StreamAnnouncePayload{"s": {StreamID: "s", MediaType: "screen", BitrateKbps: 10000}}
	return cm, room
}

// With no pressure of its own the room reads its dispatcher's queue, as it always did: a clean
// dispatcher keeps the preset.
func TestRatePressure_DefaultReadsTheDispatcher(t *testing.T) {
	cm, room := pressureRoom(t)
	defer cm.mu.Unlock()
	require.Nil(t, room.pressure, "no pressure set: the default")

	wantD, wantB := room.Dispatcher.VideoPressure()
	d, b := room.videoPressure()
	assert.Equal(t, wantD, d)
	assert.Equal(t, wantB, b)

	now := time.Now().Add(time.Hour) // past any tick the manager's own loop ran
	for i := range 4 {
		cm.rateTickLocked(room, now.Add(time.Duration(i)*rateInterval))
	}
	cm.pending = nil
	assert.Equal(t, 10000.0, room.sendRate.kbps, "a clean dispatcher keeps the preset")
}

// A pressure set on the room is what the rate control grades as its own queue: an overflow
// (floodDrops new drops in a tick) halves the rate at once.
func TestRatePressure_SetPressureIsTheQueue(t *testing.T) {
	cm, room := pressureRoom(t)
	defer cm.mu.Unlock()
	var dropped uint64
	room.pressure = func() (uint64, int) { return dropped, 0 }

	now := time.Now().Add(time.Hour) // past any tick the manager's own loop ran
	cm.rateTickLocked(room, now)
	assert.Equal(t, 10000.0, room.sendRate.kbps, "starts at the preset")
	dropped += floodDrops
	cm.rateTickLocked(room, now.Add(rateInterval))
	cm.pending = nil
	assert.Equal(t, 5000.0, room.sendRate.kbps, "an overflow of the room's own queue halves the rate")
}
