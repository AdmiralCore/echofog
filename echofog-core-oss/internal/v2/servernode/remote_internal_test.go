package servernode

import (
	"net"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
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
