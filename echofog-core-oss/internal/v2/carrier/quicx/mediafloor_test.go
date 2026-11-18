package quicx

import (
	"testing"
	"time"

	qc "github.com/apernet/quic-go/congestion"
	"github.com/apernet/quic-go/monotime"
)

type closedCC struct{ qc.CongestionControl }

func (closedCC) SetRTTStatsProvider(qc.RTTStatsProvider)  {}
func (closedCC) CanSend(qc.ByteCount) bool                { return false }
func (closedCC) HasPacingBudget(monotime.Time) bool       { return false }
func (closedCC) TimeUntilSend(qc.ByteCount) monotime.Time { return 0 }
func (closedCC) SetMaxDatagramSize(qc.ByteCount)          {}
func (closedCC) GetCongestionWindow() qc.ByteCount        { return 2400 }

// A tiny offered rate must never turn into an absurd wait.
func TestMediaFloorWaitIsBounded(t *testing.T) {
	var o offeredRate
	f := newMediaFloor(closedCC{}, &o)
	clock := time.Unix(1000, 0)
	f.now = func() time.Time { return clock }
	o.rate, o.started, o.slotAt = 1500, true, clock // just above the threshold
	f.tokens = -float64(12 * f.size.Load())
	f.last = monotime.Now()
	if d := f.TimeUntilSend(0).Sub(monotime.Now()); d > rateSlot+50*time.Millisecond || d < 0 {
		t.Fatalf("wait %v, want 0..%v", d, rateSlot)
	}
}

func TestMediaFloorFollowsTheOfferedRateAndIsBounded(t *testing.T) {
	var o offeredRate
	f := newMediaFloor(closedCC{}, &o)
	clock := time.Unix(1000, 0)
	f.now = func() time.Time { return clock }

	if f.CanSend(5000) {
		t.Fatal("nothing offered: the controller underneath rules")
	}
	// 12 Mbit/s offered for two seconds
	for i := 0; i < 8; i++ {
		for j := 0; j < 250; j++ {
			o.add(1000, clock)
		}
		clock = clock.Add(rateSlot)
	}
	if !f.CanSend(60_000) {
		t.Fatal("12 Mbit/s offered: a window of a round trip or two must be open")
	}
	if f.CanSend(10_000_000) {
		t.Fatal("the floor window is bounded by the offered rate")
	}
	// an absurd offer is capped
	for i := 0; i < 8; i++ {
		o.add(1<<30, clock)
		clock = clock.Add(rateSlot)
	}
	if r := f.floorRate(); r > maxFloorRate {
		t.Fatalf("floor rate %.0f above the cap %d", r, maxFloorRate)
	}
	// and is gone when media stops, even when the controller is asked all the time (as a busy connection
	// does): no vanishing rate is left behind
	for i := 0; i < 80; i++ { // 20 s in slots
		clock = clock.Add(rateSlot)
		f.floorRate()
	}
	if f.CanSend(60_000) || f.floorRate() != 0 {
		t.Fatalf("the floor must be gone 20 s after the last datagram (rate %v)", f.floorRate())
	}
	if d := f.TimeUntilSend(0); !d.IsZero() && d.Sub(monotime.Now()) > time.Second {
		t.Fatalf("no floor: TimeUntilSend must be the controller's, got %v ahead", d.Sub(monotime.Now()))
	}
}
