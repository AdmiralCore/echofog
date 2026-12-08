package call

import (
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// setupOutboxLocked gives a room's send queue what it needs from the call: the age at which a peer's queued video is
// cut (150 ms on a direct path, 250 ms through a relay), and what a flushed queue asks for.
func (m *CallManager) setupOutboxLocked(room *ActiveRoomState) {
	ob := room.Dispatcher.Outbox()
	if ob == nil {
		return
	}
	ob.SetAgeLimit(m.videoAgeLimit)
	ob.SetFlushHandler(func(peer types.PeerID) { go m.onVideoFlush(peer) })
}

// videoAgeLimit is how long video may wait in the queue of peer before its upper layers are cut.
func (m *CallManager) videoAgeLimit(peer types.PeerID) time.Duration {
	if l, ok := m.sender.(transport.DirectLink); ok && l.DirectLink(peer) {
		return media.AgeLimitDirect
	}
	return media.AgeLimitRelay
}

// onVideoFlush is told that the send queue dropped all the video it held for peer (the base layer had waited
// two limits): the chain of frames peer was decoding is broken, so every stream we feed it needs a key picture. It is
// asked for as that peer's own keyframe request would be (one hop up, or from our encoder), with the same rate limits.
func (m *CallManager) onVideoFlush(peer types.PeerID) {
	m.mu.Lock()
	if room := m.activeRoom; room != nil && room.StreamEngine != nil {
		now := m.now()
		for id, children := range room.StreamEngine.RelayDuties(m.selfID) {
			if slices.Contains(children, peer) {
				m.handleKeyframeRequestLocked(room, peer, id, now)
			}
		}
	}
	m.unlockAndFlush()
}
