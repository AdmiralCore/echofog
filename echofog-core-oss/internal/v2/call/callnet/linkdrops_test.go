package callnet

import (
	"testing"
	"time"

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

// The node's port queue and the transport's clock, for the statistics (STREAM-METRICS-1a).
func TestPortQueueAndClockCorrection(t *testing.T) {
	tr := New(Config{PortQueue: func() (int, int) { return 2, 9 }, Now: func() time.Time { return time.Now().Add(time.Hour) }})
	var gauge transport.PortGauge = tr
	if now, peak := gauge.PortQueue(); now != 2 || peak != 9 {
		t.Fatalf("PortQueue() = %d %d", now, peak)
	}
	var clock transport.ClockCorrector = tr
	if d := clock.ClockCorrection(); d < 59*time.Minute || d > 61*time.Minute {
		t.Fatalf("ClockCorrection() = %v", d)
	}
}
