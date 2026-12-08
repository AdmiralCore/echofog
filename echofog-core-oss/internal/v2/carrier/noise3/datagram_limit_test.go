package noise3

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// dialPair connects a noise3 client and server over loopback and returns both carriers.
func dialPair(t *testing.T) (client, server mux.Carrier) {
	t.Helper()
	l, card, addr := startNoise3(t)
	d := newClient(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	type res struct {
		c   mux.Carrier
		err error
	}
	ch := make(chan res, 1)
	go func() {
		c, err := d.Dial(ctx, carrier.DialRequest{Card: card, Addr: addr})
		ch <- res{c, err}
	}()
	server, err := l.Accept(ctx)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	r := <-ch
	if r.err != nil {
		t.Fatalf("Dial: %v", r.err)
	}
	t.Cleanup(func() { _ = r.c.Close(); _ = server.Close() })
	// the carrier needs one round trip before it sends datagrams at full size
	_, _ = r.c.OpenStream(ctx)
	return r.c, server
}

// TestADatagramTheCarrierAcceptsArrives (STREAM-FIX-1, finding F1 of STREAM-LOAD-1): SendDatagram
// may refuse a datagram, but it may not return nil and lose it. Every size is sent 20 times; a
// size that is accepted must arrive 20 times, and the others must come back as an error.
// Before the fix the inner QUIC carried 1064 bytes at most and everything above it was dropped
// in quicx.sendDatagrams without an error or a counter.
func TestADatagramTheCarrierAcceptsArrives(t *testing.T) {
	client, server := dialPair(t)
	ctx := t.Context()
	for _, size := range []int{600, 900, 1000, 1050, 1060, 1070, 1100, 1232} {
		accepted, got := 0, 0
		for i := 0; i < 20; i++ {
			if err := client.SendDatagram(make([]byte, size)); err != nil {
				continue
			}
			accepted++
			rc, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
			if _, err := server.ReceiveDatagram(rc); err == nil {
				got++
			}
			cancel()
		}
		t.Logf("datagram of %4d bytes: %2d accepted, %2d arrived", size, accepted, got)
		if got != accepted {
			t.Errorf("a datagram of %d bytes: %d accepted without an error, %d arrived", size, accepted, got)
		}
	}
}

// The carriers noise3 hands out (accepted, routed, sibling) are wrappers; they must still report what
// the QUIC carrier under them lost, or the counter is blind on the server side.
func TestAcceptedAndDialedCarriersReportTheirDatagramLoss(t *testing.T) {
	client, server := dialPair(t)
	for name, c := range map[string]mux.Carrier{"client": client, "server": server} {
		t.Logf("%s %T", name, c)
		if _, ok := c.(mux.DatagramLossCounter); !ok {
			t.Errorf("%s carrier %T does not report datagram loss", name, c)
		}
	}
}
