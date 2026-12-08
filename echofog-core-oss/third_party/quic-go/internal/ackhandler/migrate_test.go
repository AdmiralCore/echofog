package ackhandler

import (
	"testing"

	"github.com/apernet/quic-go/congestion"
	"github.com/apernet/quic-go/internal/monotime"
	"github.com/apernet/quic-go/internal/protocol"
	"github.com/apernet/quic-go/internal/utils"
)

// A path migration must not throw away a controller installed with SetCongestionControl
// (STREAM-FIX-2): the replacement is Reno, which sits on the loss floor for the rest of the connection.
func TestMigratedPathKeepsAnInstalledController(t *testing.T) {
	h := NewSentPacketHandler(0, 1200, utils.NewRTTStats(), &utils.ConnectionStats{}, true, false,
		func(protocol.PacketNumber) {}, protocol.PerspectiveClient, false, nil, utils.DefaultLogger).(*sentPacketHandler)
	h.SetCongestionControl(&stubCC{})
	before := h.getCongestionControl()
	h.MigratedPath(monotime.Now(), 1200)
	if h.getCongestionControl() != before {
		t.Fatal("the installed controller was replaced on migration")
	}

	plain := NewSentPacketHandler(0, 1200, utils.NewRTTStats(), &utils.ConnectionStats{}, true, false,
		func(protocol.PacketNumber) {}, protocol.PerspectiveClient, false, nil, utils.DefaultLogger).(*sentPacketHandler)
	was := plain.getCongestionControl()
	plain.MigratedPath(monotime.Now(), 1200)
	if plain.getCongestionControl() == was {
		t.Fatal("without an installed controller the default is reset on migration, as before")
	}
}

type stubCC struct{}

func (*stubCC) SetRTTStatsProvider(congestion.RTTStatsProvider)  {}
func (*stubCC) TimeUntilSend(congestion.ByteCount) monotime.Time { return 0 }
func (*stubCC) HasPacingBudget(monotime.Time) bool               { return true }
func (*stubCC) OnPacketSent(monotime.Time, congestion.ByteCount, congestion.PacketNumber, congestion.ByteCount, bool) {
}
func (*stubCC) CanSend(congestion.ByteCount) bool { return true }
func (*stubCC) MaybeExitSlowStart()               {}
func (*stubCC) OnPacketAcked(congestion.PacketNumber, congestion.ByteCount, congestion.ByteCount, monotime.Time) {
}
func (*stubCC) OnCongestionEvent(congestion.PacketNumber, congestion.ByteCount, congestion.ByteCount) {
}
func (*stubCC) OnRetransmissionTimeout(bool)              {}
func (*stubCC) SetMaxDatagramSize(congestion.ByteCount)   {}
func (*stubCC) InSlowStart() bool                         { return false }
func (*stubCC) InRecovery() bool                          { return false }
func (*stubCC) GetCongestionWindow() congestion.ByteCount { return 0 }
