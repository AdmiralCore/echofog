package node_test

import (
	"testing"

	"github.com/echofog/echofog-core/internal/v2/node"
)

// A relayed link counts as a failed direct one only when something could try: hole punching, or an
// address in the peer's card (CALL-RELAY-1).
func TestDirectTriedNeedsPunchingOrAnAddress(t *testing.T) {
	t.Parallel()
	unknown := node.DeviceID{7}

	w := newRelayWorld(t, false)
	if w.a.rt.DirectTried(unknown) {
		t.Fatal("no punching and no card: nothing tries a direct path")
	}
	w.openChat(t)
	if !w.a.rt.DirectTried(w.b.id.DeviceID) {
		t.Fatal("the card of B names an address: a direct dial is tried")
	}

	if !newRelayWorld(t, true).a.rt.DirectTried(unknown) {
		t.Fatal("hole punching is on: a direct path is tried")
	}
}
