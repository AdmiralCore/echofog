package frame

// DgramAttach is the payload of DGRAM_ATTACH (services.md §6.2, feature relay-datagram).
type DgramAttach struct {
	PathID     uint64
	CID        uint64
	MaxPayload uint32
}

// Append is not written yet.
func (a DgramAttach) Append(b []byte) []byte { return b }

// ParseDgramAttach is not written yet.
func ParseDgramAttach(p []byte) (DgramAttach, error) { return DgramAttach{}, ErrMalformed }
