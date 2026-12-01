package punch

// Keyed is the optional part of a Net whose socket has a masking key of its own (services.md §6.4):
// the key goes out in PUNCH_OFFER next to the addresses, and the peer's key from its offer is the
// one to dial with.
type Keyed interface {
	// Mask is the 33-byte masking key to offer; nil when the card of the node names it.
	Mask() []byte
	// SetPeerMask takes the key of the peer's newest offer; nil when it sent none.
	SetPeerMask(mask []byte)
}
