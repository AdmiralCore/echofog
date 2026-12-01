package call

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// FREEZE-1c item 4: the call of the preview gate from PublishLocalRTP. A screen's packet is decided by the gate
// (the preview's copy goes on from there); a camera's packet never reaches it. Without the call (or with the
// wrong role) the gate never decides, and this test goes red.
func TestPublishLocalRTPRunsThePreviewGateForTheScreenOnly(t *testing.T) {
	var id types.PeerID
	id[0] = 0x77
	cm := newCallManager(nil, nil, id)
	br, err := bridge.NewLocalMediaBridge(bridge.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer br.Close()
	cm.activeRoom = &ActiveRoomState{Bridge: br, localByRole: map[string]string{bridge.RoleScreen: "screen-1", bridge.RoleCamera: "cam-1"}}
	m := videolayer.Mark{TID: 0, Start: true, End: true, Count: 1}

	cm.PublishLocalRTP(bridge.RoleCamera, packet(t, 1, 1000, &m))
	if cm.preview.seen {
		t.Fatal("a camera packet reached the preview gate")
	}
	cm.PublishLocalRTP(bridge.RoleScreen, packet(t, 2, 2000, &m))
	if !cm.preview.seen {
		t.Fatal("a screen packet did not reach the preview gate")
	}
}
