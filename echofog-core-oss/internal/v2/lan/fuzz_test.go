package lan

import (
	"crypto/rand"
	"net/netip"
	"testing"
)

// FuzzDatagram: any bytes, any length, either socket: never a panic, never more than one datagram out.
func FuzzDatagram(f *testing.F) {
	a, b, _, _ := pair(f)
	good := bd(f, a)
	f.Add(good, false)
	f.Add(good, true)
	f.Add([]byte{}, false)
	r := make([]byte, PacketLen)
	rand.Read(r)
	f.Add(r, true)
	src := netip.MustParseAddrPort("192.168.1.10:40001")
	f.Fuzz(func(t *testing.T, data []byte, unicast bool) {
		if len(data) > 2000 {
			data = data[:2000]
		}
		res := b.e.Receive(b.ifc, src, unicast, data)
		if len(res.Out) > 1 {
			t.Fatalf("%d datagrams out", len(res.Out))
		}
		for _, o := range res.Out {
			if len(o.Data) != PacketLen {
				t.Fatalf("out of %d bytes", len(o.Data))
			}
		}
	})
}
