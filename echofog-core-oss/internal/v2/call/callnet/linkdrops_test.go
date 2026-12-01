package callnet

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/transport"
)

// What a call lost on its own side of the links was in no log (CALL-RELAY-2a).
func TestLinkDropsAreTheNodesAndTheRates(t *testing.T) {
	tr := New(Config{Drops: func() (uint64, uint64, uint64) { return 3, 5, 7 }, MaxPerSecond: 1})
	for range 4 {
		tr.Deliver(Inbound{Type: 0xffff})
	}
	want := transport.LinkDrops{Port: 3, Session: 5, Carrier: 7, Rate: 3}
	var counter transport.DropCounter = tr
	if got := counter.LinkDrops(); got != want {
		t.Fatalf("LinkDrops() = %+v, want %+v", got, want)
	}
}
