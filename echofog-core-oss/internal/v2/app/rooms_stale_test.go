package app_test

import (
	"context"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// An announcement of a room that lay on the way for long speaks of a room that may be gone, whether it came
// as a letter of a member or over chat/2.
func TestAnAnnouncementThatLayOnTheWayDoesNotMoveARoomOverChat(t *testing.T) {
	w, ns, id := sessionTeam(t, 2)
	alice, bob := ns[0], ns[1]
	w.cut()
	b := enterRoom(t, bob, id)
	w.mend()
	peer := types.PeerPubKeyToID(types.PeerPublicKey(alice.pub))
	tell := func(stored time.Time, nonce string) {
		t.Helper()
		md := fmt.Sprintf(`fogcall2:{"v":1,"k":"alive","g":%q,"r":"room","c":"call_older","o":%q,"d":%q,"f":%q,"ag":25,"lv":true,"nm":1,"nc":%q}`,
			id, peer.String(), peer.String(), hex.EncodeToString(alice.node[:]), nonce)
		if _, err := bob.app.TakeIncoming(app.WithStored(context.Background(), stored), alice.node, &chatpb.PersonalMessageProto{Metadata: md}); err != nil {
			t.Fatal(err)
		}
	}
	tell(w.clk.Now().Add(-time.Hour), "QQQQQQQQQQQ")
	if roomOf(t, bob, id).CallID != b.CallID {
		t.Fatal("an announcement of an hour ago moved a room just entered")
	}
	tell(w.clk.Now(), "UUUUUUUUUUU")
	if roomOf(t, bob, id).CallID != "call_older" {
		t.Fatal("a fresh announcement did not move a room just entered")
	}
}
