package quicx

import (
	"testing"
	"time"

	qc "github.com/apernet/quic-go/congestion"
	"github.com/apernet/quic-go/monotime"
)

// sendingCC is a closed controller that also takes what is sent.
type sendingCC struct{ closedCC }

func (sendingCC) OnPacketSent(monotime.Time, qc.ByteCount, qc.PacketNumber, qc.ByteCount, bool) {}

// The QUIC window, what is in flight and what QUIC declared lost, for a call's statistics
// (STREAM-METRICS-1a). Read from the controller's own callbacks: it is not safe to ask from outside.
func TestMediaFloorKeepsWhatTheStatisticsRead(t *testing.T) {
	var o offeredRate
	f := newMediaFloor(sendingCC{}, &o)
	clock := time.Unix(1000, 0)
	f.now = func() time.Time { return clock }
	f.OnPacketSent(monotime.Time(1), 5000, 1, 1200, true)
	if s := f.snapshot(); s.CwndBytes != 2400 || s.InflightBytes != 5000 || s.LostPackets != 0 {
		t.Fatalf("after a packet: %+v", s)
	}
	f.OnCongestionEventEx(6200, monotime.Time(2), []qc.AckedPacketInfo{{BytesAcked: 1200}}, []qc.LostPacketInfo{{BytesLost: 1200}, {BytesLost: 1000}})
	if s := f.snapshot(); s.InflightBytes != 2800 || s.LostPackets != 2 {
		t.Fatalf("after an ack and two losses: %+v", s)
	}
}

type fixedRTT struct{ qc.RTTStatsProvider }

func (fixedRTT) SmoothedRTT() time.Duration { return 40 * time.Millisecond }
func (fixedRTT) MinRTT() time.Duration      { return 30 * time.Millisecond }

func TestMediaFloorKeepsTheConnectionsRoundTrip(t *testing.T) {
	var o offeredRate
	f := newMediaFloor(sendingCC{}, &o)
	f.rtt = fixedRTT{}
	f.OnPacketSent(monotime.Time(1), 1200, 1, 1200, true)
	if s := f.snapshot(); s.RTT != 40*time.Millisecond {
		t.Fatalf("round trip %v", s.RTT)
	}
}
