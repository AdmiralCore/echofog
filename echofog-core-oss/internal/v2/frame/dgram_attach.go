package frame

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// MaxDgramAttach is the largest DGRAM_ATTACH payload.
const MaxDgramAttach = 32

// DgramAttach is the payload of DGRAM_ATTACH (services.md §6.2, feature relay-datagram):
// DgramAttach { uint64 path_id = 1; uint64 cid = 2; uint32 max_payload = 3; }. It names a datagram
// circuit and the relay path of the session whose sealed datagrams it carries.
type DgramAttach struct {
	// PathID is a live relay path of the session the frame travels on.
	PathID uint64
	// CID is the circuit ID the relay drew for the datagram circuit.
	CID uint64
	// MaxPayload is the largest RELAY_DGRAM payload the sender's session with the relay takes; 0 says
	// that session is a byte stream and the circuit is of no use.
	MaxPayload uint32
}

// Append encodes the frame canonically: fields in order, zero values omitted.
func (a DgramAttach) Append(b []byte) []byte {
	b = pbUint(b, 1, a.PathID)
	b = pbUint(b, 2, a.CID)
	return pbUint(b, 3, uint64(a.MaxPayload))
}

// ParseDgramAttach decodes DGRAM_ATTACH. Field numbers must not decrease, a circuit ID of 0 names
// no circuit, and fields of a later version are skipped (versioning.md §3.5).
func ParseDgramAttach(p []byte) (DgramAttach, error) {
	var a DgramAttach
	var last protowire.Number
	for len(p) > 0 {
		num, typ, n := protowire.ConsumeTag(p)
		if n < 0 || num < 1 || num < last {
			return DgramAttach{}, malformed("dgram_attach tag")
		}
		last = num
		p = p[n:]
		switch num {
		case 1, 2, 3:
			if typ != protowire.VarintType {
				return DgramAttach{}, malformed("dgram_attach field type")
			}
			v, n := protowire.ConsumeVarint(p)
			if n < 0 || (num == 3 && v > 0xffffffff) {
				return DgramAttach{}, malformed("dgram_attach value")
			}
			p = p[n:]
			switch num {
			case 1:
				a.PathID = v
			case 2:
				a.CID = v
			case 3:
				a.MaxPayload = uint32(v)
			}
		default:
			n := protowire.ConsumeFieldValue(num, typ, p)
			if n < 0 {
				return DgramAttach{}, malformed("dgram_attach unknown field")
			}
			p = p[n:]
		}
	}
	if a.CID == 0 {
		return DgramAttach{}, malformed("dgram_attach without a circuit")
	}
	return a, nil
}
