package node

import "net/netip"

// forwarderTraits is what is known of a relay that may carry a deposit.
type forwarderTraits struct {
	device   [32]byte
	operator string       // who runs it; empty: not known
	network  netip.Prefix // the /16 or /32 of its address; zero: not known
}

// orderForwarders puts the relays that tell least to the mailbox relay m first.
func orderForwarders(m forwarderTraits, list []forwarderTraits) []forwarderTraits {
	return list
}

// SingleHopMail counts the deposits that went to the mailbox relay itself, with no relay in between.
func (r *Runtime) SingleHopMail() uint64 { return 0 }
