//go:build !android && !ios

package call

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
)

// The media of the others goes on arriving while the bridge is replaced: both roads to the new bridge,
// of speech and of a stream, are safe under the race detector.
func TestRebuildBridgeWhileTheMediaArrives(t *testing.T) {
	old, err := bridge.NewLocalMediaBridge(bridge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	room := &ActiveRoomState{Bridge: old, rewind: newRewindHub(time.Now, defaultRewindConfig()),
		localStreams: map[string]signaling.StreamAnnouncePayload{}, watching: map[string]bool{}}
	room.rewind.sink = old
	room.rewind.off["s"] = true // the live feed goes straight to the tracks
	m := &CallManager{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), now: time.Now, activeRoom: room}

	// A unit is held in the tap, between reading the room and handing the unit to its bridge, while the bridge
	// is replaced. Sleeps, not channels: a channel would order the two and hide the race from the detector.
	m.OnMedia = func(*media.MediaPacket) { time.Sleep(500 * time.Millisecond) }
	for _, arrive := range []func(){
		func() { m.OnLocalAudio(&media.MediaPacket{Kind: media.FrameAudio, Payload: []byte{1}}) },
		func() { m.OnLocalVideo(&media.MediaPacket{Kind: media.FrameVideo, StreamID: "s", Payload: []byte{1}}) },
	} {
		done := make(chan struct{})
		go func() { defer close(done); arrive() }()
		time.Sleep(100 * time.Millisecond)
		if _, err := m.RebuildBridgeOffer(); err != nil {
			t.Errorf("rebuild: %v", err)
		}
		<-done
	}
	_ = room.Bridge.Close()
}
