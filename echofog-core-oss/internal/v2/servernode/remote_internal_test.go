package servernode

import (
	"context"
	"net"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
)

type remoteStub struct{ mux.Carrier }

func (remoteStub) RemoteAddr() net.Addr { return &net.UDPAddr{IP: net.IPv4(8, 8, 8, 8), Port: 4000} }

// The runtime reads the address of a caller from the carrier it accepted: without it the server
// reports no observed address and sends no PEER_ADDR (DIRECT-WHY-COUNTRY-1).
func TestCountingCarrierForwardsTheRemoteAddress(t *testing.T) {
	remote := func(c mux.Carrier) string {
		r, ok := c.(interface{ RemoteAddr() net.Addr })
		if !ok || r.RemoteAddr() == nil {
			return ""
		}
		return r.RemoteAddr().String()
	}
	if got := remote(&countingCarrier{Carrier: remoteStub{}}); got != "8.8.8.8:4000" {
		t.Errorf("remote address %q, want that of the wrapped carrier", got)
	}
	if got := remote(&countingCarrier{Carrier: lossStub{}}); got != "" {
		t.Errorf("a carrier without an address gave %q", got)
	}
}

// A ws2 listener without the client-address header of its CDN knows the proxy only, on the public
// listener and on that of invitations.
func TestOnlyABehindProxyListenerHidesTheRemoteAddress(t *testing.T) {
	for name, tc := range map[string]struct {
		src    node.ListenerSource
		hidden bool
	}{
		"ws2":                   {node.WS2Listener{}, true},
		"ws2 with the header":   {node.WS2Listener{ClientIPHeader: "CF-Connecting-IP"}, false},
		"noise3":                {node.Noise3Listener{}, false},
		"reality2 of the cover": {node.Reality2Listener{}, false},
	} {
		l, err := wrapAccess(tc.src, oneCarrier{c: remoteStub{}}, nil, newGate(nil, newTrafficMeter(), nil))
		if err != nil {
			t.Fatal(err)
		}
		c, err := l.Accept(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		got := c.(interface{ RemoteAddr() net.Addr }).RemoteAddr()
		if (got == nil) != tc.hidden {
			t.Errorf("%s: remote address %v, hidden wanted %v", name, got, tc.hidden)
		}
	}
}

type oneCarrier struct {
	carrier.Listener
	c mux.Carrier
}

func (l oneCarrier) Accept(context.Context) (mux.Carrier, error) { return l.c, nil }
