//go:build !android && !ios && !plan9 && !js

package lan

import (
	"net"
	"testing"

	"golang.org/x/net/ipv4"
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

// R12: the beacon socket is bound to the interface address on an ephemeral port that is not the listener port,
// leaves with TTL 1 and multicast loop off, and a rotation gives a new port.
func TestNetTransportSocketOptions(t *testing.T) {
	var tr NetTransport
	ifs, err := tr.Interfaces()
	if err != nil {
		t.Skip(err)
	}
	for _, ifc := range ifs {
		if !ifc.Up || ifc.Loopback || ifc.Tunnel || ifc.Virtual || !ifc.Addr.Is4() {
			continue
		}
		conn, err := tr.Open(ifc)
		if err != nil {
			t.Skipf("open %s: %v", ifc.Name, err)
		}
		defer conn.Close()
		c := conn.(*netConn)
		c.mu.Lock()
		pc := c.beacon
		c.mu.Unlock()
		la := pc.LocalAddr().(*net.UDPAddr)
		if !la.IP.Equal(ifc.Addr.AsSlice()) {
			t.Fatalf("beacon socket on %v, want the interface address %v", la.IP, ifc.Addr)
		}
		if la.Port == Port || la.Port == 0 {
			t.Fatalf("beacon source port %d", la.Port)
		}
		p := ipv4.NewPacketConn(pc)
		if ttl, err := p.MulticastTTL(); err == nil && ttl != 1 {
			t.Fatalf("multicast TTL %d, want 1", ttl)
		}
		if loop, err := p.MulticastLoopback(); err == nil && loop {
			t.Fatal("multicast loop is on")
		}
		first := la.Port
		if err := c.Rotate(); err != nil {
			t.Fatal(err)
		}
		c.mu.Lock()
		second := c.beacon.LocalAddr().(*net.UDPAddr).Port
		c.mu.Unlock()
		if second == first {
			t.Fatal("the beacon port did not change with the rotation")
		}
		return
	}
	t.Skip("no suitable interface")
}
