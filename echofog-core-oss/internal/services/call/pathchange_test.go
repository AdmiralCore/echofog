package call

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// REG-PATH-1. What the rate control learned of a path (what it carried when full, where trouble
// began) is the path's: on another path it holds the stream down for nothing.

func changedPathRig(t *testing.T) (*rateRig, *pathSender) {
	rg, s := pathRig(t)
	rg.room.ConnectedPeers[rg.viewer] = tree.PeerNodeProfile{PeerID: rg.viewer}
	rg.clean(5000)
	rg.cm.pathEventsLocked(rg.room, rg.now) // the path the stream began on: no change
	r := &rg.room.sendRate
	r.kbps, r.carried, r.ceiling, r.from = 5000, 5500, 6000, 0
	return rg, s
}

func move(s *pathSender, peer types.PeerID, id uint64, kind string) {
	i := s.paths[peer]
	i.ID, i.Kind = id, kind
	s.paths[peer] = i
}

func TestPathChange_TheRateForgetsTheOldPathAndClimbs(t *testing.T) {
	rg, s := changedPathRig(t)
	move(s, rg.viewer, 7, "direct")
	rg.cm.pathEventsLocked(rg.room, rg.now)
	r := &rg.room.sendRate
	assert.Equal(t, 5000.0, r.kbps, "the rate stays")
	assert.Zero(t, r.carried, "what the old path carried says nothing of the new one")
	assert.Zero(t, r.ceiling)

	// reports of the first second were measured partly on the old path
	rate := rg.tick(5000, media.Feedback{Level: media.PathHeavy, Kbps: rg.arrives(2000), Loss: 0.2, DelayMs: 90})
	rate = rg.tick(rate, media.Feedback{Level: media.PathHeavy, Kbps: rg.arrives(2000), Loss: 0.2, DelayMs: 90})
	assert.Equal(t, 5000.0, rate, "no cut for the switch itself")
	for range 10 {
		rate = rg.clean(rate)
	}
	assert.GreaterOrEqual(t, rate, 8000.0, "a short ramp on the new path")
	// a second later the reports count again (what a full path carried is the most of four ticks)
	for range rateCarriedOf {
		rate = rg.tick(rate, media.Feedback{Level: media.PathHeavy, Kbps: rg.arrives(3000), DelayMs: 300})
	}
	assert.Less(t, rate, 5000.0)
}

// A path seen for the first time is no change, and a path lost and found again as another is.
func TestPathChange_OnlyAnotherPathIsAChange(t *testing.T) {
	rg, s := changedPathRig(t)
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(time.Second))
	assert.Equal(t, 5500.0, rg.room.sendRate.carried, "the same path")
	kept := s.paths[rg.viewer]
	delete(s.paths, rg.viewer)
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(2*time.Second))
	s.paths[rg.viewer] = kept
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(3*time.Second))
	assert.Equal(t, 5500.0, rg.room.sendRate.carried, "the same path, back")
	delete(s.paths, rg.viewer)
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(4*time.Second))
	s.paths[rg.viewer] = kept
	move(s, rg.viewer, 9, "relay")
	rg.cm.pathEventsLocked(rg.room, rg.now.Add(5*time.Second))
	assert.Zero(t, rg.room.sendRate.carried)
}

// The viewer's side: the path to the one who feeds a watched stream changed.
func TestPathChange_ToTheParentResetsTheWatchedStreamsMeter(t *testing.T) {
	rg, s := pathRig(t)
	room := rg.room
	room.watching["w"] = true
	require.True(t, room.StreamEngine.ApplyManifest(&tree.StreamManifest{StreamID: "w", Broadcaster: rg.viewer, Epoch: 1,
		Subscribers: []types.PeerID{rg.cm.selfID}, ParentMap: map[types.PeerID]types.PeerID{rg.cm.selfID: rg.viewer},
		DistributionTree: map[types.PeerID][]types.PeerID{rg.viewer: {rg.cm.selfID}}}))
	room.ConnectedPeers[rg.viewer] = tree.PeerNodeProfile{PeerID: rg.viewer}
	rg.cm.pathEventsLocked(room, rg.now)
	assert.Zero(t, room.Dispatcher.PathChanges("w"))
	move(s, rg.viewer, 7, "direct")
	rg.cm.pathEventsLocked(room, rg.now.Add(time.Second))
	assert.Equal(t, 1, room.Dispatcher.PathChanges("w"))
	assert.Zero(t, room.Dispatcher.PathChanges("s"), "an own stream is not watched")
}

// The way to the coordinator has just changed: its silence is the old path's, and no new coordinator is
// elected until two pings had their time on the new one.
func TestPathChange_NoElectionRightAfterTheCoordinatorsPathChanged(t *testing.T) {
	rg, s := changedPathRig(t)
	room := rg.room
	room.Coordinator, room.joined, room.everJoined, room.candidate = rg.viewer, true, true, types.PeerID{}
	room.LastTreePulse = rg.now
	room.LastCoordPulse = rg.now.Add(-time.Minute) // silent for long
	move(s, rg.viewer, 7, "relay")
	rg.cm.pathEventsLocked(room, rg.now)

	rg.cm.memberTickLocked(room, rg.now.Add(pingInterval))
	assert.Equal(t, rg.viewer, room.Coordinator)
	assert.Equal(t, types.PeerID{}, room.candidate, "no election on the heels of the path change")
	assert.Empty(t, room.suspects)

	rg.cm.memberTickLocked(room, rg.now.Add(2*pingInterval))
	assert.True(t, room.suspects[rg.viewer], "still silent after two pings: the election goes on")
}
