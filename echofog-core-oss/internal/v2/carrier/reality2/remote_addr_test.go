package reality2

import (
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/tls"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// remoteOf is what a relay learns of a client from the carrier it came in on.
func remoteOf(t *testing.T, c mux.Carrier) netip.AddrPort {
	t.Helper()
	r, ok := c.(interface{ RemoteAddr() net.Addr })
	if !ok {
		t.Fatalf("%T has no RemoteAddr: the relay cannot tell its clients apart", c)
	}
	a := r.RemoteAddr()
	if a == nil {
		t.Fatalf("%T has a nil RemoteAddr", c)
	}
	ap, err := netip.ParseAddrPort(a.String())
	if err != nil {
		t.Fatalf("%T: RemoteAddr %q: %v", c, a, err)
	}
	return ap
}

// Every client of a relay on reality2-tcp shows its own address, and the carrier says it.
func TestTCPServerCarrierTellsWhoCalled(t *testing.T) {
	r := newTCPRig(t)
	seen := map[netip.AddrPort]bool{}
	for i := 0; i < 2; i++ {
		_, s := r.pair(t)
		ap := remoteOf(t, s)
		if ap.Addr() != netip.MustParseAddr("127.0.0.1") || ap.Port() == 0 {
			t.Fatalf("remote %v, want a port of 127.0.0.1", ap)
		}
		seen[ap] = true
	}
	if len(seen) != 2 {
		t.Fatalf("two clients, %d addresses: %v", len(seen), seen)
	}
}

// And on reality2-quic.
func TestQUICServerCarrierTellsWhoCalled(t *testing.T) {
	coverAddr := newCoverServer(t)
	sk, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	local := udp.LocalAddr().(*net.UDPAddr)
	cert := testCertificate(t)
	ln, err := Listen(udp, ListenerConfig{
		Cover: CoverProfile{Group: tls.X25519, Cert: &cert}, Masks: []MaskKey{{Private: sk}},
		Addrs: []string{AddressString("127.0.0.1", uint32(local.Port))}, CoverAddr: coverAddr,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	seen := map[netip.AddrPort]bool{}
	for i := 0; i < 2; i++ {
		got := make(chan mux.Carrier, 1)
		go func() {
			c, _ := ln.Accept(ctx)
			got <- c
		}()
		c, err := NewDialer(DialerConfig{Group: tls.X25519}).Dial(ctx, carrier.DialRequest{Card: testCard(t, sk),
			Addr: testAddrPB(t, "127.0.0.1", uint32(local.Port), "cover.example")})
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		defer c.Close()
		s := <-got
		if s == nil {
			t.Fatal("no connection accepted")
		}
		defer s.Close()
		ap := remoteOf(t, s)
		if ap.Addr() != netip.MustParseAddr("127.0.0.1") || ap.Port() == 0 || ap.Port() == uint16(local.Port) {
			t.Fatalf("remote %v, want a port of the client on 127.0.0.1", ap)
		}
		seen[ap] = true
	}
	if len(seen) != 2 {
		t.Fatalf("two clients, %d addresses: %v", len(seen), seen)
	}
}
