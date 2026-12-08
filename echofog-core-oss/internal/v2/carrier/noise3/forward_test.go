package noise3

import (
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// lossStub is a carrier that has its own datagram limit and its own loss counts; a wrapper that does not
// forward them hides what the carrier under it lost (STREAM-FIX-1, condition У1).
type lossStub struct{ mux.Carrier }

var offeredToStub atomic.Int64

func (lossStub) OfferMedia(n int)     { offeredToStub.Add(int64(n)) }
func (lossStub) MaxDatagramSize() int { return 1064 }
func (lossStub) DatagramLoss() mux.DatagramLoss {
	return mux.DatagramLoss{QueueFull: 1, TooLarge: 2, Failed: 4}
}

// the wrapper must give the limit and the losses of the carrier it wraps.
func checkForwarded(t *testing.T, name string, c mux.Carrier) {
	t.Helper()
	if got := c.MaxDatagramSize(); got != 1064 {
		t.Errorf("%s: MaxDatagramSize = %d, want the wrapped carrier's 1064", name, got)
	}
	offeredToStub.Store(0)
	mux.OfferMedia(c, 7)
	if got := offeredToStub.Load(); got != 7 {
		t.Errorf("%s: OfferMedia did not reach the wrapped carrier (%d)", name, got)
	}
	lc, ok := c.(mux.DatagramLossCounter)
	if !ok {
		t.Errorf("%s: does not implement mux.DatagramLossCounter", name)
		return
	}
	if got := lc.DatagramLoss(); got != (mux.DatagramLoss{QueueFull: 1, TooLarge: 2, Failed: 4}) {
		t.Errorf("%s: DatagramLoss = %+v, want the wrapped carrier's", name, got)
	}
}

func TestNoise3WrappersForwardLimitAndLoss(t *testing.T) {
	checkForwarded(t, "acceptedCarrier", &acceptedCarrier{Carrier: lossStub{}})
	checkForwarded(t, "sibCarrier", &sibCarrier{Carrier: lossStub{}})
	checkForwarded(t, "routedCarrier", &routedCarrier{Carrier: lossStub{}})
}
