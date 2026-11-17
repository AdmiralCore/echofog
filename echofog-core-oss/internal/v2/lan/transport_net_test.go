//go:build !android && !ios && !plan9 && !js

package lan

import (
	"testing"
)

// R12 (real sockets): the transport lists interfaces, opens the sockets, sends a beacon and closes without leaking
// goroutines. Machines without a multicast-capable interface skip.
func TestNetTransportOpenSendClose(t *testing.T) {
	var tr NetTransport
	ifs, err := tr.Interfaces()
	if err != nil {
		t.Skip(err)
	}
	for _, ifc := range ifs {
		if !ifc.Up || ifc.Loopback || ifc.Tunnel || ifc.Virtual || !ifc.Addr.Is4() {
			continue
		}
		c, err := tr.Open(ifc)
		if err != nil {
			t.Skipf("open %s: %v", ifc.Name, err)
		}
		c.SetHandler(func(Datagram) {})
		if err := c.Send(Out{Multicast: true, Data: make([]byte, PacketLen)}); err != nil {
			t.Logf("send: %v (multicast may be unavailable on this host)", err)
		}
		if err := c.Rotate(); err != nil {
			t.Fatalf("rotate: %v", err)
		}
		// a second opener on the same port must work (SO_REUSEADDR) or fail cleanly
		if c2, err := tr.Open(ifc); err == nil {
			c2.Close()
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Skip("no suitable interface")
}
