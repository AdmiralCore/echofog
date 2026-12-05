package media

import (
	"encoding/binary"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// Forward error correction for stream video. A lost fragment used to cost a NACK round trip at best, and a keyframe at
// worst; a keyframe is a hundred fragments or more, so on a path that loses one packet in a hundred it rarely arrived
// whole either, and the picture froze until one did.
//
// The broadcaster follows every frame with Reed-Solomon parity over its sealed fragments (fecrs.go). Whoever misses no
// more of a block than it has parities, a viewer or a relay in the tree, rebuilds them at once and without asking
// anybody. Relays forward the parity as it came (it cannot be checked by itself), from the stream's feeder only: a
// rebuilt fragment is the sealed one, and it is authenticated like any other before it is relayed or played.

const (
	// rsShare is the parity a stream goes out with until one is set for it (SetParityShare), a share of its fragments;
	// at any share above none every block gets one parity at least.
	rsShare = 0.10

	fecClasses     = 3                      // layer classes of a layered stream, each its own blocks
	fecGroupAge    = 100 * time.Millisecond // an open block older than this is sent as it is
	fecKeep        = time.Second            // fragments and parities kept for repairs
	fecMaxUnits    = 4096                   // units kept per stream
	fecMaxParities = 256                    // blocks waiting for fragments, per stream

	// fecFragHeader is what the parity covers of a fragment besides its ciphertext: its unit's
	// timestamp and the ciphertext length. The rest of its header follows from the parity's.
	fecFragHeader = 4 + 2
	// fecReserve is what video fragments leave free so that a parity, its header and the largest
	// fragment it covers, still fits one datagram.
	fecReserve = 31
)

// fecRef names one fragment: the unit's seq, the fragment's index, the unit's fragment count.
type fecRef struct {
	seq   uint32
	idx   uint8
	count uint8
}

// fecRebuilt is a wire fragment rebuilt from parity, and the peer that parity came from: the
// fragment is taken as that peer's, not as the one's whose fragment completed the block.
type fecRebuilt struct {
	raw  []byte
	from types.PeerID
}

// fecFrag is one fragment of a unit as the parity sees it.
type fecFrag struct {
	ts    uint32
	chunk []byte
}

// fecKey is a stream's blocks of one layer class: a layered stream keeps the classes apart, so a
// relay that leaves the upper layers out for a child sends it the parities of the rest whole.
type fecKey struct {
	streamID string
	class    uint8
}

// fecUnit is what a receiver holds of one unit.
type fecUnit struct {
	count uint8
	frags [MaxFragments]*fecFrag
	at    time.Time
}

// fecClassOf is the class of a unit's groups: its layer, the top ones together.
func fecClassOf(rtp []byte) (uint8, bool) {
	m, _, ok := videolayer.Find(rtp)
	switch {
	case !ok:
		return 0, false
	case m.Key || m.TID == 0:
		return 0, true
	case m.TID == 1:
		return 1, true
	}
	return 2, true
}

// rtpPayload is the payload of an RTP packet, past its header, CSRCs and extension; nil when the
// packet is too short to be one.
func rtpPayload(b []byte) []byte {
	if len(b) < 12 || b[0]>>6 != 2 {
		return nil
	}
	off := 12 + 4*int(b[0]&0x0f)
	if b[0]&0x10 != 0 { // extension
		if len(b) < off+4 {
			return nil
		}
		off += 4 + 4*int(binary.BigEndian.Uint16(b[off+2:off+4]))
	}
	if len(b) <= off {
		return nil
	}
	return b[off:]
}

// rtpMarker reports the RTP marker bit: the last packet of a video frame.
func rtpMarker(b []byte) bool { return len(b) >= 12 && b[1]&0x80 != 0 }

// rtpKeyframe reports whether an H.264 RTP packet carries part of a keyframe: an IDR slice, or the
// SPS or PPS that come with one (single NAL unit, STAP-A or FU-A).
func rtpKeyframe(b []byte) bool {
	p := rtpPayload(b)
	if len(p) == 0 {
		return false
	}
	isKey := func(t byte) bool { return t == 5 || t == 7 || t == 8 }
	switch t := p[0] & 0x1f; t {
	case 24: // STAP-A: [hdr][size:2][nal]...
		for off := 1; off+3 <= len(p); {
			n := int(binary.BigEndian.Uint16(p[off : off+2]))
			if n == 0 || off+2+n > len(p) {
				break
			}
			if isKey(p[off+2] & 0x1f) {
				return true
			}
			off += 2 + n
		}
		return false
	case 28: // FU-A: [indicator][fu header]
		return len(p) >= 2 && isKey(p[1]&0x1f)
	default:
		return isKey(t)
	}
}

// rtpKeyframeEnd reports whether an H.264 RTP packet ends a keyframe: the last packet of a frame
// whose own payload is part of one.
func rtpKeyframeEnd(b []byte) bool { return rtpMarker(b) && rtpKeyframe(b) }
