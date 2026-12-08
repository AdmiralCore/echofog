package v2api

import (
	"context"
	"encoding/hex"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The time a message of chat/2 came to lie where it was got from reaches the app: an announcement of a
// room that lay long makes no room.
func TestComposeHandsTheAppWhenAMessageWasStored(t *testing.T) {
	h := newHost(t, nil)
	var seen node.Config
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	ctx := context.Background()
	g, err := c.App.CreateGroup(ctx, "Команда", "", app.GroupPrivate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.App.GroupChannelSave(ctx, g.ID, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	self := [32]byte(h.account.NodeID())
	pub, _ := AccountPub(h.account.Public())
	peer := types.PeerPubKeyToID(types.PeerPublicKey(pub[:]))
	tell := func(stored time.Time, nonce string) bool {
		t.Helper()
		md := fmt.Sprintf(`fogcall2:{"v":1,"k":"alive","g":%q,"r":"room","c":"call_other","o":%q,"d":%q,"f":%q,"ag":25,"lv":true,"nm":1,"nc":%q}`,
			g.ID, peer.String(), peer.String(), hex.EncodeToString(self[:]), nonce)
		if err := seen.ChatEvents.Message(chat.Incoming{From: self, Message: &chatpb.PersonalMessageProto{Metadata: md}, Stored: stored}); err != nil {
			t.Fatal(err)
		}
		_, ok := c.App.ActiveGroupCall(g.ID, "room")
		return ok
	}
	if tell(time.Now().Add(-time.Hour), "QQQQQQQQQQQ") {
		t.Fatal("an announcement stored an hour ago made a room")
	}
	if !tell(time.Now(), "UUUUUUUUUUU") {
		t.Fatal("a fresh announcement made no room")
	}
}
