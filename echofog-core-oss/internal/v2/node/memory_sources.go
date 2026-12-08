package node

import (
	"slices"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// IsPerson says that the account with this key is a contact or shares a group with this node: its
// nodes are ways to a person, and their addresses are not kept.
func (r *Runtime) IsPerson(account [32]byte) bool {
	if r.cfg.ChatContacts != nil && slices.Contains(r.cfg.ChatContacts(), keys.New(keys.Ed25519, account[:]).ID()) {
		return true
	}
	return r.cfg.ChatMembers != nil && r.cfg.ChatMembers.Member(account)
}

// OwnServers are the servers (never a person's device or a node of somebody this node talks with) it
// has registered at as a relay, over a session it opened itself. They may be remembered as ways back
// into the network: what is kept of them is what their own card says in the handshake, never an
// address somebody else named. A server that is only known is none of them.
func (r *Runtime) OwnServers() map[[32]byte]string {
	out := map[[32]byte]string{}
	if r.table == nil || r.relayc == nil {
		return out
	}
	for _, est := range r.table.Sessions() {
		if est == nil || est.Peer == nil || est.Session == nil || est.Role != session.RoleInitiator ||
			!liveSession(est) || !r.relayc.registeredAt(est.Session) {
			continue
		}
		card, err := objects.VerifyCard(est.Peer.Raw, r.carrierClock.Now())
		if err != nil || card.Body.GetRole() != objects.RoleServer || r.IsPerson([32]byte(card.Account.Key())) {
			continue
		}
		out[est.Peer.DeviceID] = "relay"
	}
	return out
}

// ReachedCard is the card of a device this node has a session with over a direct path, as it said it in the handshake.
// A node met through a relay has not seen the address of this one, and a remembered node is dialed directly: it gives
// no card to remember.
func (r *Runtime) ReachedCard(peer DeviceID) (*objects.Card, bool) {
	r.mu.Lock()
	table := r.table
	r.mu.Unlock()
	if table == nil {
		return nil, false
	}
	est := table.ByPeer([32]byte(peer))
	if est == nil || est.Peer == nil || est.Session == nil || !liveSession(est) || r.viaNow(peer, est) == ViaRelay {
		return nil, false
	}
	card, err := objects.VerifyCard(est.Peer.Raw, r.carrierClock.Now())
	return card, err == nil
}
