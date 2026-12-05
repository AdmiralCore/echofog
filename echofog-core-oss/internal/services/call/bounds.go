package call

import (
	"log/slog"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Bounds a coordinator and a member keep on what one peer can make the call hold (SEC-CALL-2). Past a bound the
// request is dropped and counted (BoundDrops); nobody is disconnected for it.
const (
	// maxStreamsPerMember bounds the streams (and their announcements) one broadcaster has in a call: a screen and a
	// camera are two, and a few more leave room for a stream being replaced.
	maxStreamsPerMember = 8
	// maxCallMembers bounds the members of a call without a door as the door bounds its seats (services.md 9.4).
	maxCallMembers = door.MaxSeats
)

// BoundDrops counts what was dropped at a bound: a stream or an announcement past maxStreamsPerMember, a join past
// maxCallMembers.
func (m *CallManager) BoundDrops() uint64 { return m.boundDrops.Load() }

// streamsOfLocked counts the streams broadcaster has registered in the call.
func streamsOfLocked(room *ActiveRoomState, broadcaster types.PeerID) int {
	n := 0
	for _, sm := range room.StreamEngine.Snapshot() {
		if sm.Broadcaster == broadcaster {
			n++
		}
	}
	return n
}

// keepAnnounceLocked stores an announcement unless it is a new one past maxStreamsPerMember for its broadcaster,
// which is dropped and counted. It reports whether the announcement is kept.
func (m *CallManager) keepAnnounceLocked(room *ActiveRoomState, ann signaling.StreamAnnouncePayload) bool {
	if _, known := room.announces[ann.StreamID]; !known {
		n := 0
		for _, a := range room.announces {
			if a.Broadcaster == ann.Broadcaster {
				n++
			}
		}
		if n >= maxStreamsPerMember {
			m.boundDropLocked("announce", ann.Broadcaster)
			return false
		}
	}
	room.announces[ann.StreamID] = ann
	if room.Dispatcher != nil {
		room.Dispatcher.SetRefRecovery(ann.StreamID, ann.RefRecovery)
	}
	return true
}

// boundDropLocked counts and logs (folded per peer) a request dropped at a bound.
func (m *CallManager) boundDropLocked(what string, peer types.PeerID) {
	m.boundDrops.Add(1)
	m.lim.Log(m.logger, slog.LevelWarn, "bound:"+what+":"+peer.String(), "Dropped a call request past its bound",
		"what", what, "peer", calllog.Peer(peer), "dropped_total", m.boundDrops.Load())
}
