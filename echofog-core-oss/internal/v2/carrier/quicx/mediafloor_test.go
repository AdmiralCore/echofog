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
	// and decays when media stops
	clock = clock.Add(10 * time.Second)
	if f.CanSend(60_000) || f.floorRate() != 0 {
		t.Fatalf("the floor must be gone 10 s after the last datagram (rate %.0f)", f.floorRate())
	}
}
