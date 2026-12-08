package punch

import (
	"encoding/binary"
	"hash/crc32"
	"testing"
)

// The datagrams that open a NAT look like the connectivity checks of WebRTC (RFC 8445, RFC 5389): a STUN Binding
// Request with the attributes a browser sends and a right FINGERPRINT. The peer drops them either way.
func TestJunkIsAStunBindingRequest(t *testing.T) {
	e := &Engine{}
	e.cfg.Rand = func(n int64) int64 { return n - 1 }
	for range 32 {
		b := e.stunCheck()
		if len(b) < JunkSizeMin || len(b) > JunkSizeMax || len(b)%4 != 0 {
			t.Fatalf("length %d", len(b))
		}
		if binary.BigEndian.Uint16(b) != 0x0001 || int(binary.BigEndian.Uint16(b[2:])) != len(b)-20 ||
			binary.BigEndian.Uint32(b[4:]) != 0x2112a442 {
			t.Fatalf("header %x", b[:20])
		}
		seen := map[uint16]int{}
		last := 0
		for at := 20; at < len(b); {
			typ, n := binary.BigEndian.Uint16(b[at:]), int(binary.BigEndian.Uint16(b[at+2:]))
			if at+4+n > len(b) {
				t.Fatalf("attribute %#04x runs past the end", typ)
			}
			seen[typ], last = at, at
			at += 4 + (n+3)&^3
		}
		for _, typ := range []uint16{0x0006, 0x0024, 0x0008, 0x8028} { // USERNAME, PRIORITY, MESSAGE-INTEGRITY, FINGERPRINT
			if _, ok := seen[typ]; !ok {
				t.Fatalf("no attribute %#04x", typ)
			}
		}
		at := seen[0x8028]
		if at != last || binary.BigEndian.Uint32(b[at+4:]) != crc32.ChecksumIEEE(b[:at])^0x5354554e {
			t.Fatalf("FINGERPRINT is not last or does not match")
		}
	}
}
