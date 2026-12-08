//go:build !android && !ios

package bridge

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// The bridge to the window is counted apart, so that its troubles are not taken for the network's
// (STREAM-METRICS-1a).
func TestBridgeCountsWhatItWasGivenAndWhatItDropped(t *testing.T) {
	b, err := NewLocalMediaBridge(Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err := b.PushRemoteVideo(&media.MediaPacket{StreamID: "s", Payload: []byte("not rtp")}); err == nil {
		t.Fatal("a unit that is not RTP was taken")
	}
	unit := make([]byte, 40)
	unit[0], unit[1] = 0x80, 96
	if err := b.PushRemoteVideo(&media.MediaPacket{StreamID: "s", Payload: unit}); err != nil {
		t.Fatal(err)
	}
	_, _ = b.RestartOffer() // a link nobody answered has nothing to restart: the try is counted
	if got := b.Counters(); got != (Counters{Units: 2, Dropped: 1, Restarts: 1}) {
		t.Fatalf("Counters() = %+v", got)
	}
}
