package v2api

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
)

type stateTeller struct{ fakeMessenger }

func (stateTeller) SubscribeStates(fn func(app.MessageState)) func() {
	fn(app.MessageState{ID: "m1", State: app.StateStale, Reason: "why"})
	return func() {}
}

func TestAStaleMessageAndItsReasonReachTheWindow(t *testing.T) {
	var got MessageStateDTO
	NewMsgBackend(stateTeller{}).OnMessageState(func(d MessageStateDTO) { got = d })
	if got.ID != "m1" || got.State != "stale" || got.Reason != "why" {
		t.Fatalf("%+v", got)
	}
}

// A mutual contact is seen when a letter of theirs lay down on a relay or came; nobody else is.
func TestOnlyAMutualContactIsShownWhenLastHeard(t *testing.T) {
	h := newHost(t, nil)
	var seen node.Config
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	if c.States.Why == nil {
		t.Fatal("the states do not know why a message failed")
	}
	friend, other := [32]byte{0x51}, [32]byte{0x52}
	if err := h.cfg.App.Store.Put([]byte("c/"+hex.EncodeToString(friend[:])), []byte(`{"a":"friend","t":1}`)); err != nil {
		t.Fatal(err)
	}
	stored := time.Now().Add(-5 * time.Minute).Truncate(time.Second)
	for _, from := range [][32]byte{friend, other} {
		if err := seen.ChatEvents.Message(chat.Incoming{From: from, Message: &chatpb.PersonalMessageProto{Text: "hi", Timestamp: stored.Unix()}, Stored: stored}); err != nil {
			t.Fatal(err)
		}
	}
	b := NewMsgBackend(c.App)
	row := func(peer [32]byte, request bool) int64 {
		return b.row(b.names(), app.ConvEntry{Ref: app.ChatRef{Kind: app.KindDM, ID: hex.EncodeToString(peer[:])}, Kind: "direct",
			PeerID: hex.EncodeToString(peer[:]), Request: request}, nil).LastSeen
	}
	if got := row(friend, false); got != stored.UnixMilli() {
		t.Fatalf("the contact: %d, want %d", got, stored.UnixMilli())
	}
	if row(friend, true) != 0 || row(other, false) != 0 {
		t.Fatal("shown for somebody who is no mutual contact")
	}
}
