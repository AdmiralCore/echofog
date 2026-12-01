package node

// When this node may try a direct path with a peer (services.md §6.4).

import (
	"net/netip"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// DirectPolicy is what the application says about direct paths.
type DirectPolicy struct {
	// Enabled is the user's switch "direct connections", asked each time. Nil: on.
	Enabled func() bool
	// Peer says whether the account behind node may learn this node's address: a contact the user
	// keeps or a member of a shared space. It is asked for a node without a listener, whose address
	// is in no card. Nil: accepted contacts only.
	Peer func(node [32]byte) bool
}

// directContact says whether a node without a listener may give its address to node.
func (r *Runtime) directContact(node [32]byte) bool { return false }

// peerAddrOf is the PEER_ADDR that came with a carrier: that of a relay circuit.
func peerAddrOf(c mux.Carrier) netip.AddrPort { return netip.AddrPort{} }
