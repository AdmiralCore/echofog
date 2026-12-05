package call

import (
	"time"

	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// RefEncoder is a LocalEncoder that can code its next picture without those after a given one.
type RefEncoder interface {
	LocalEncoder
	// RefRecovery reports whether this encoder, on this device, can.
	RefRecovery() bool
	// InvalidateRefs has the next picture refer to none newer than the one with RTP timestamp
	// afterTS, and marks it a recovery frame. false: it cannot serve this.
	InvalidateRefs(afterTS uint32) bool
}

// refUpState is what a relay passes up a stream of its children's ref_invalidate.
type refUpState struct {
	pending             bool
	after, seen         uint32
	sent                time.Time
	sentAfter, sentSeen uint32
	sends               int
}

func (m *CallManager) handleRefInvalidateLocked(room *ActiveRoomState, from types.PeerID, p signaling.RefInvalidatePayload, now time.Time) {
}
