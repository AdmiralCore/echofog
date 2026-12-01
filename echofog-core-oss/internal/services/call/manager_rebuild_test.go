package call

import (
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
)

// A bridge that gave up is replaced by a new one, in the same call: the room is the same, the old bridge
// is closed, and the window gets the offer of the new one (STREAM-FREEZE-3).
func TestRebuildBridgeKeepsTheCall(t *testing.T) {
	old, err := bridge.NewLocalMediaBridge(bridge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	room := &ActiveRoomState{Bridge: old, localStreams: map[string]signaling.StreamAnnouncePayload{}, watching: map[string]bool{}}
	m := &CallManager{
		logger:     slog.New(slog.NewTextHandler(io.Discard, nil)),
		now:        time.Now,
		activeRoom: room,
	}
	offer, err := m.RebuildBridgeOffer()
	if err != nil {
		t.Fatalf("rebuild: %v", err)
	}
	if !strings.Contains(offer, "v=0") {
		t.Fatalf("the offer is not SDP: %q", offer[:min(20, len(offer))])
	}
	if m.activeRoom != room {
		t.Fatal("the room changed: the call did not stay")
	}
	if room.Bridge == old || room.Bridge == nil {
		t.Fatal("the room still holds the old bridge")
	}
	if err := old.Close(); err != nil {
		// closing again must not hurt: the rebuild already closed it
		t.Logf("second close: %v", err)
	}
}

// Without a call there is nothing to rebuild.
func TestRebuildBridgeNeedsACall(t *testing.T) {
	m := &CallManager{logger: slog.New(slog.NewTextHandler(io.Discard, nil)), now: time.Now}
	if _, err := m.RebuildBridgeOffer(); err == nil {
		t.Fatal("a rebuild with no call must fail")
	}
}
