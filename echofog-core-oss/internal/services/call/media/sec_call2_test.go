package media

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// SEC-CALL-2: the key of epoch 0 comes from the invite's secret, which every invite holder (a member that left, one that
// never joined) knows. After the first rotation a unit sealed under it is taken only for the switch window
// (RoomKeyGrace), not for the rest of the call.
func TestRoomKeyIsRefusedAfterTheSwitchWindow(t *testing.T) {
	r := newSignRig(t, false)
	require.NoError(t, r.d.SetMediaKey(r.callKey, nil, time.Now().Add(-RoomKeyGrace-time.Second)))

	r.feed(t, r.mallory, r.unit(t, r.alice, r.roomKey, nil, 1, "an invite holder under the room key"))
	assert.Zero(t, r.played(), "a unit under the room key was played long after the first rotation")

	r.feed(t, r.alice, r.unit(t, r.alice, r.callKey, nil, 2, "alice under the call key"))
	assert.Equal(t, 1, r.played(), "the call key does not open: the test is not driving the path")
}

// Within the switch window a unit under the room key is still taken: a member that has not switched yet is heard.
func TestRoomKeyIsTakenWithinTheSwitchWindow(t *testing.T) {
	r := newSignRig(t, false)
	require.NoError(t, r.d.SetMediaKey(r.callKey, nil, time.Now()))
	r.feed(t, r.alice, r.unit(t, r.alice, r.roomKey, nil, 1, "alice has not switched yet"))
	assert.Equal(t, 1, r.played(), "a unit under the room key was refused within the switch window")
}

// The window is counted from the first key, not the newest: a second rotation does not reopen the room key.
func TestRoomKeyWindowIsNotReopenedByALaterKey(t *testing.T) {
	r := newSignRig(t, false)
	require.NoError(t, r.d.SetMediaKey(r.callKey, nil, time.Now().Add(-RoomKeyGrace-time.Second)))
	require.NoError(t, r.d.SetMediaKey(newKey(t), nil, time.Now()))
	r.feed(t, r.mallory, r.unit(t, r.alice, r.roomKey, nil, 1, "an invite holder under the room key"))
	assert.Zero(t, r.played(), "a later key reopened the room key")
}
