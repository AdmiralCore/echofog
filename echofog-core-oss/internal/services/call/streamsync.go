package call

import (
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// What ends a stream at a member (docs/protocol/v2/drafts/stream-sync-order.md).
//
// A room_sync does not: it goes to a member directly, while a stream's tree and its close are flooded
// down the voice tree, so a sync built before a stream started can arrive after the stream. A stream
// ends with its stream_close. When that was lost, the heartbeats of the coordinator the member follows
// tell: they take the way the close takes. One of them alone says nothing, as it may be an old one.
const (
	// streamDoubtHeartbeats and streamDoubtAfter: how many heartbeats in a row, over how long, must
	// say the same against what this node holds of a stream before it acts on them.
	streamDoubtHeartbeats = 3
	streamDoubtAfter      = 2 * time.Second
	// reregisterInterval is how often a broadcaster asks again for a stream the heartbeat lacks.
	reregisterInterval = 2 * time.Second
)

// heartbeatRun is the heartbeats in a row that said the same thing against a stream.
type heartbeatRun struct {
	n     int
	since time.Time
}

// streamDoubts is what the followed coordinator's heartbeats have said lately against the streams
// this node holds.
type streamDoubts struct {
	from   types.PeerID            // the coordinator whose heartbeats are counted
	absent map[string]heartbeatRun // streams the heartbeats do not list
	behind map[string]heartbeatRun // streams they list at an epoch below the one held here
	back   map[string]heartbeatRun // streams that ended here and they go on listing
	epoch  uint64                  // the epoch of the call the run of back was counted in
}

// addToRun counts one more heartbeat against a stream and reports whether the run is long enough to act
// on; the run is then over.
func addToRun(runs *map[string]heartbeatRun, streamID string, now time.Time) bool {
	if *runs == nil {
		*runs = make(map[string]heartbeatRun)
	}
	r := (*runs)[streamID]
	if r.n == 0 {
		r.since = now
	}
	r.n++
	if r.n >= streamDoubtHeartbeats && now.Sub(r.since) >= streamDoubtAfter {
		delete(*runs, streamID)
		return true
	}
	(*runs)[streamID] = r
	return false
}

// confirmStreamLocked notes that something said a stream is there: a count of heartbeats without it
// starts again.
func (m *CallManager) confirmStreamLocked(room *ActiveRoomState, streamID string) {
	delete(room.doubts.absent, streamID)
}

// newLeadLocked forgets what was counted and asked under the lead that just ended.
func newLeadLocked(room *ActiveRoomState) {
	room.doubts = streamDoubts{}
	room.registeredAt = nil // the next coordinator has not been asked: it is told at once if it lacks a stream
}

// heldStreamsLocked is every stream this node holds a tree or an announcement of.
func heldStreamsLocked(room *ActiveRoomState) []string {
	ids := room.StreamEngine.ActiveStreams()
	for id := range room.announces {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids
}

// judgeStreamsLocked holds what this node keeps of the call's streams against a heartbeat it took
// from the coordinator it follows.
func (m *CallManager) judgeStreamsLocked(room *ActiveRoomState, from types.PeerID, hb signaling.CoordinatorHeartbeatPayload, now time.Time) {
	if from != room.doubts.from {
		if room.doubts.from != (types.PeerID{}) {
			newLeadLocked(room)
		}
		room.doubts.from = from
	}

	m.takeBackListedLocked(room, from, hb, now)

	// a stream of ours it lacks it is told of again, and ours is never ended over that
	for id, ann := range room.localStreams {
		if _, listed := hb.Streams[id]; !listed && now.Sub(room.registeredAt[id]) >= reregisterInterval {
			m.logger.Info("The coordinator does not list our stream, registering it again", "stream", id,
				"coordinator", calllog.Peer(from))
			// it starts the stream's tree anew: take whatever it sends next
			room.StreamEngine.Rewind(id)
			ann.Profile = room.MyProfile
			m.registerOwnStreamLocked(room, ann, now)
		}
	}

	for _, id := range heldStreamsLocked(room) {
		epoch, listed := hb.Streams[id]
		if !listed {
			delete(room.doubts.behind, id)
			if _, own := room.localStreams[id]; own {
				continue
			}
			if addToRun(&room.doubts.absent, id, now) {
				m.logger.Info("The coordinator no longer lists a stream, closing it", "stream", id,
					"coordinator", calllog.Peer(from))
				m.closeStreamLocalLocked(room, id) // its close flood never reached us
			}
			continue
		}
		m.confirmStreamLocked(room, id)
		if sm, ok := room.StreamEngine.GetStreamManifest(id); !ok || epoch >= sm.Epoch {
			delete(room.doubts.behind, id)
		} else if addToRun(&room.doubts.behind, id, now) {
			// The coordinator counts this stream's tree from lower than we do, and has for a while:
			// it started it anew (a coordinator that took over without it was told of it again).
			// Its next manifest is taken; the stream and the watch stay.
			m.treeLog.Info("Our tree of a stream is not the coordinator's, taking its next one", "stream", id,
				"our_epoch", sm.Epoch, "coordinator_epoch", epoch)
			room.StreamEngine.Rewind(id)
		}
	}
}

// takeBackListedLocked lets a stream that ended here be learnt again when the coordinator goes on
// listing it: this node closed it while the call had not (it led a half of its own for a moment), or it
// lost both floods of a new registration of the ID, and a room_sync does not bring back an ended ID.
// It takes as long a run of heartbeats as closing does, so heartbeats from before a close are not
// enough, and one that does not list the stream starts it again. Only heartbeats of the epoch this
// node is at count, and another epoch starts the run again. Nothing is opened here but the ID: the
// stream comes back the ordinary way, with the next room_sync or flooded tree.
func (m *CallManager) takeBackListedLocked(room *ActiveRoomState, from types.PeerID, hb signaling.CoordinatorHeartbeatPayload, now time.Time) {
	if hb.Epoch != room.Epoch {
		return // sent before the voice tree this node knows was built, or after one it does not know yet
	}
	if room.doubts.epoch != hb.Epoch {
		room.doubts.back, room.doubts.epoch = nil, hb.Epoch
	}
	for id := range room.doubts.back {
		if _, listed := hb.Streams[id]; !listed {
			delete(room.doubts.back, id)
		}
	}
	for id := range hb.Streams {
		if !room.Dispatcher.StreamEnded(id) {
			delete(room.doubts.back, id)
			continue
		}
		if addToRun(&room.doubts.back, id, now) {
			m.logger.Info("The coordinator goes on listing a stream that ended here, taking it again", "stream", id,
				"coordinator", calllog.Peer(from))
			room.Dispatcher.OpenStream(id) // the next room_sync brings its tree
		}
	}
}

// registerOwnStreamLocked asks the coordinator to register a stream of ours.
func (m *CallManager) registerOwnStreamLocked(room *ActiveRoomState, ann signaling.StreamAnnouncePayload, now time.Time) {
	if room.registeredAt == nil {
		room.registeredAt = make(map[string]time.Time)
	}
	room.registeredAt[ann.StreamID] = now
	m.toCoordinatorLocked(room, signaling.ActionStreamRegister, ann)
}
