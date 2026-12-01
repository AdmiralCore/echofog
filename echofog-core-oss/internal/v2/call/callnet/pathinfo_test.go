package callnet

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// What the path a call's media takes is like, for the stream's statistics (STREAM-METRICS-1a).

type tellingLink struct{ info mux.LinkInfo }

func (tellingLink) PathKinds() map[mux.PathKind]int                    { return map[mux.PathKind]int{mux.PathRelay: 1} }
func (tellingLink) SendDatagramVia(mux.PathKind, uint64, []byte) error { return nil }
func (l tellingLink) LinkInfo() (mux.LinkInfo, bool)                   { return l.info, true }
func (l tellingLink) ActivePath() (uint64, mux.PathKind, bool) {
	return l.info.PathID, l.info.Kind, true
}

type oneLink struct{ l tellingLink }

func (o oneLink) Link([32]byte) (route.Link, bool) { return o.l, true }

func TestPathInfoIsTheLinks(t *testing.T) {
	link := tellingLink{mux.LinkInfo{
		PathID: 3, Kind: mux.PathRelay, RTT: 80 * time.Millisecond, MinRTT: 50 * time.Millisecond,
		Carrier: mux.CarrierStats{CwndBytes: 100000, InflightBytes: 4000, LostPackets: 9, RTT: 40 * time.Millisecond}, HasCarrier: true,
		CarrierName: "reality2-quic", Queue: 2, QueuePeak: 70, Loss: mux.DatagramLoss{QueueFull: 5, Aged: 6},
	}}
	tr := New(Config{Links: oneLink{link}})
	var teller transport.PathTeller = tr
	want := transport.PathInfo{
		ID: 3, Kind: "relay", RTT: 80 * time.Millisecond, MinRTT: 50 * time.Millisecond,
		HasCarrier: true, CwndBytes: 100000, InflightBytes: 4000, QuicLost: 9, CarrierRTT: 40 * time.Millisecond,
		Queue: 2, QueuePeak: 70, DropFull: 5, DropAged: 6, Carrier: "reality2-quic",
	}
	if got, ok := teller.PathInfo(types.PeerID{1}); !ok || got != want {
		t.Fatalf("PathInfo = %+v %v, want %+v", got, ok, want)
	}
	if id, kind, ok := teller.ActivePath(types.PeerID{1}); !ok || id != 3 || kind != "relay" {
		t.Fatalf("ActivePath = %d %q %v", id, kind, ok)
	}
}

// The largest burst of media in 10 ms since it was last asked: a key frame sent at once.
func TestBurstPeakIsTheMostSentWithinTenMilliseconds(t *testing.T) {
	now := time.Unix(1000, 0)
	tr := New(Config{Links: oneLink{tellingLink{mux.LinkInfo{Kind: mux.PathRelay}}}, Now: func() time.Time { return now }})
	send := func(n int) {
		for range n {
			if err := tr.SendUnreliableFrame(types.PeerID{1}, transport.MediaVideo, []byte("v")); err != nil {
				t.Fatal(err)
			}
		}
	}
	var meter transport.BurstMeter = tr
	send(90)
	now = now.Add(20 * time.Millisecond)
	send(7)
	if got := meter.TakeBurstPeak(); got != 90 {
		t.Fatalf("burst %d, want 90", got)
	}
	now = now.Add(20 * time.Millisecond)
	send(3)
	if got := meter.TakeBurstPeak(); got != 3 {
		t.Fatalf("burst since the last read %d, want 3", got)
	}
}
