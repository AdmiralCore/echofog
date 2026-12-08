package node

// When this node may try a direct path with a peer (services.md §6.4). Each side decides for itself,
// at the time of use; a side for which a condition fails asks for no address, gives none and sends
// no datagram.

import (
	"context"
	"net/netip"
	"sync"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/punch"
)

// DirectPolicy is what the application says about direct paths.
type DirectPolicy struct {
	// Enabled is the user's switch "direct connections", asked each time. Nil: on.
	Enabled func() bool
	// Peer says whether the account behind node may learn this node's address: a contact the user
	// keeps or a member of a shared space. It is asked for a node without a listener, whose address
	// is in no card, and for every node when it is set. Nil: a node without a listener tells accepted
	// contacts only; one with a listener tells whoever the other conditions let.
	Peer func(node [32]byte) bool
}

// directOwn is every condition that does not depend on the peer. It also decides whether addresses
// are asked for and given: whatever fails here fails closed.
func (r *Runtime) directOwn() bool { return r.directOwnRefusal() == "" }

// directOwnRefusal is the first of those conditions that fails, in words for the journal; "" when
// all hold.
func (r *Runtime) directOwnRefusal() string {
	switch {
	case !r.punchEnabled():
		return "punching unavailable"
	case r.egress != nil, r.cfg.DialContext != nil:
		// behind a proxy, or with sockets opened by somebody else: a datagram beside them would
		// show the address
		return "behind a proxy"
	case r.cfg.Cards.Visibility() == cards.Anonymous, r.cfg.Profile.Guard:
		return "anonymous or guard mode"
	case r.cfg.Profile.LowPower, r.Background() == BackgroundSuspended:
		return "low power or suspended"
	case r.CallRoute() == route.Relay:
		return "call route is relay"
	case r.cfg.Direct.Enabled != nil && !r.cfg.Direct.Enabled():
		return "direct connections are switched off"
	case r.directCountry() == "":
		return "own country unknown"
	}
	return ""
}

// directCountry is the own country by which a direct path is decided (wire.md §1, D21 rule 3): the
// user's setting, else the platform's hint, else GeoIP of a public address of this node. An address
// seen by others counts only when two networks agree on it (§7.2): one report never decides it.
func (r *Runtime) directCountry() string {
	r.countryMu.Lock()
	user, hint, off := r.countryUser, r.countryHint, r.countryOff
	r.countryMu.Unlock()
	switch {
	case off:
		return ""
	case user != "":
		return user
	case hint != "":
		return hint
	}
	return r.ownCountry()
}

// directContact says whether a node without a listener may give its address to node.
func (r *Runtime) directContact(node [32]byte) bool {
	if f := r.cfg.Direct.Peer; f != nil {
		return f(node)
	}
	return r.contactAccepted(node)
}

// peerAddrOf is the PEER_ADDR that came with a carrier: that of a relay circuit.
func peerAddrOf(c mux.Carrier) netip.AddrPort {
	if p, ok := c.(interface{ PeerAddr() netip.AddrPort }); ok {
		return p.PeerAddr()
	}
	return netip.AddrPort{}
}

// relayOf is the device of the relay a carrier is a circuit through.
func relayOf(c mux.Carrier) [32]byte {
	if p, ok := c.(interface{ RelayDevice() [32]byte }); ok {
		return p.RelayDevice()
	}
	return [32]byte{}
}

// Mask and SetPeerMask pass punch.Keyed on to a network that has a key of its own.
func (n *netOnUse) Mask() []byte {
	if k, ok := n.use().(punch.Keyed); ok {
		return k.Mask()
	}
	return nil
}

func (n *netOnUse) SetPeerMask(mask []byte) {
	if k, ok := n.use().(punch.Keyed); ok {
		k.SetPeerMask(mask)
	}
}

// hidesAddress says whether only a peer that may learn this node's address is told it: a node without
// a listener, one that punches from a socket of its own, and any node whose application says by
// Direct.Peer who may. The address a listener node offers is not always the one in its card (an
// advertised host that is another machine), so the answer of the application counts there too.
func (r *Runtime) hidesAddress() bool {
	if _, ok := r.cfg.PunchNet.(*PunchSocket); ok || r.cfg.Direct.Peer != nil {
		return true
	}
	return r.ReachOnly()
}

// mayKeepPunched says whether the peer of a live session may still know this node's address.
func (r *Runtime) mayKeepPunched(device DeviceID) bool {
	est := r.liveMainSession(device)
	if est == nil || est.Peer == nil {
		return true // no session left: its paths end with it
	}
	if r.accessMgr != nil && r.barred(est.Peer.NodeID) {
		return false
	}
	return !r.hidesAddress() || r.directContact(est.Peer.NodeID)
}

// netOnUse takes the punch network of a session when the engine first needs it, which is only when
// punching is allowed: a node whose conditions fail has an engine, to answer an offer with an empty
// one, and does not touch the network.
type netOnUse struct {
	get  func() punch.Net
	once sync.Once
	net  punch.Net
}

func (n *netOnUse) use() punch.Net {
	n.once.Do(func() { n.net = n.get() })
	return n.net
}

func (n *netOnUse) OwnAddrs() []netip.AddrPort { return n.use().OwnAddrs() }

func (n *netOnUse) SendJunk(to netip.AddrPort, b []byte) error { return n.use().SendJunk(to, b) }

func (n *netOnUse) Dial(ctx context.Context, targets []netip.AddrPort, budget int) (mux.Carrier, error) {
	return n.use().Dial(ctx, targets, budget)
}
