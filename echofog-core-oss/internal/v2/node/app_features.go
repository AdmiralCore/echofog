package node

import "github.com/echofog/echofog-core/internal/v2/frame"

// AppFeatures is what the applications put in Config.Features (the desktop, the phone and the server
// node), besides what the profile adds. observed-addr: the responder tells the dialer the address it
// sees it at, from which a node learns its public address and the kind of its NAT (wire.md §7.2).
// card-push: a changed card (the LAN key of a network just marked, a new contacts key) reaches the
// peer on the session it has (objects.md §3.6).
// path-migration is not here: the client profiles turn it on and a server node does not offer it
// (registries.md §5).
func AppFeatures() []uint32 {
	return []uint32{uint32(frame.FeatureObservedAddr), uint32(frame.FeatureCardPush), uint32(frame.FeatureRelayDatagram)}
}
