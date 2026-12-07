package node

import (
	"errors"

	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/relay"
)

// noteCircuitRefused writes why no relay gave a circuit for a first path to a node: what a relay
// answered if one did (the anchor's answer when the others had none), else how the try failed. The
// line names no address and only the start of the node.
func (r *Runtime) noteCircuitRefused(peer NodeID, relays int, err error, atAnchor *relay.RefusedError) {
	var refused *relay.RefusedError
	if !errors.As(err, &refused) {
		refused = atAnchor
	}
	reason := DialFailureClass(err)
	if refused != nil {
		reason = "unavailable"
		if refused.Reason == relay.ReasonLimit {
			reason = "limit"
		}
	}
	r.relayFailed.noteRelayFailed(peer, reason, r.clock.Now())
	r.log.Info("relay: circuit refused", "reason", reason, "peer", chat.ShortID(peer[:]), "relays", relays)
}
