package node

import (
	"slices"

	"github.com/echofog/echofog-core/internal/v2/dht"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// IsContact says that the account is one of the contacts: its nodes are ways to a person, and under
// "only through a relay" they are not dialed.
func (r *Runtime) IsContact(account [32]byte) bool {
	return r.cfg.ChatContacts != nil && slices.Contains(r.cfg.ChatContacts(), account)
}

// OwnServers are the servers (never a person's device) this node has a session with that it opened itself, and what each
// is to it: "relay" (it registers there) or "entry" (a server of its own routing table). They may be
// remembered as ways back into the network: what is kept of them is what their own card says in the
// handshake, never an address somebody else named.
func (r *Runtime) OwnServers() map[[32]byte]string {
	out := map[[32]byte]string{}
	if r.table == nil {
		return out
	}
	known := r.RoutingTable()
	for _, est := range r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Session == nil || est.Role != session.RoleInitiator ||
			!liveSession(est) {
			continue
		}
		card, err := objects.VerifyCard(est.Peer.Raw, r.carrierClock.Now())
		if err != nil || card.Body.GetRole() != objects.RoleServer || r.IsContact(card.NodeID) {
			continue
		}
		switch device := est.Peer.DeviceID; {
		case est.Peer.Flags&objects.FlagRelay != 0:
			out[device] = "relay"
		case est.Peer.Flags&objects.FlagDHTServer != 0 && known != nil && known.Has(dht.DeviceID(device)):
			out[device] = "entry"
		}
	}
	return out
}
