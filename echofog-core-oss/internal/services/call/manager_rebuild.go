package call

import (
	"errors"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
)

// RebuildBridgeOffer makes a new media bridge for the call when the old one has given up
// (STREAM-FREEZE-3): the old bridge is closed, the new one takes its place with the same callbacks, the
// rewind hub follows it, and the offer of the new bridge is returned for the window to answer. The call
// stays: the room, the media of the others and our sending go on; the keyframes of the streams we watch
// and send are asked again, so the new bridge's slots fill from the next keyframes.
func (m *CallManager) RebuildBridgeOffer() (string, error) {
	m.mu.Lock()
	room := m.activeRoom
	if room == nil {
		m.mu.Unlock()
		return "", errors.New("call room not initialized")
	}
	b, err := bridge.NewLocalMediaBridge(bridge.Options{
		OnLocalRTP:              m.onWebviewRTP,
		OnSlot:                  m.onBridgeSlot,
		OnState:                 m.onBridgeLink,
		OnKeyframeNeeded:        m.requestKeyframe,
		OnPreviewKeyframeNeeded: m.previewKeyframe,
	})
	if err != nil {
		m.mu.Unlock()
		return "", err
	}
	old := room.Bridge
	room.Bridge = b
	if room.rewind != nil {
		room.rewind.setSink(b)
	}
	var streams []string
	for id := range room.localStreams {
		streams = append(streams, id)
	}
	for id, on := range room.watching {
		if on {
			streams = append(streams, id)
		}
	}
	m.mu.Unlock()

	if old != nil {
		_ = old.Close()
	}
	for _, id := range streams {
		m.requestKeyframe(id)
	}
	m.logger.Info("Media bridge rebuilt: the call goes on", "streams", len(streams))
	return b.CreateOffer()
}
