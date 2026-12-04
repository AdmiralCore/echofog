package v2api

import (
	"encoding/hex"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// A call the chat hands over rings or is missed by the time the relay got it: Compose passes that
// time on to the calls of the app.
func TestComposeGivesTheCallsTheTimeALetterLayDown(t *testing.T) {
	h := newHost(t, nil)
	var seen node.Config
	h.cfg.OnConfig = func(c *node.Config) { seen = *c }
	c, err := Compose(h.cfg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	friend := [32]byte{0x42}
	// the record of a contact, as the app keeps it
	if err := h.cfg.App.Store.Put([]byte("c/"+hex.EncodeToString(friend[:])), []byte(`{"a":"friend","t":1}`)); err != nil {
		t.Fatal(err)
	}
	if !c.App.IsContact(friend) {
		t.Fatal("not a contact")
	}
	var got []app.CallState
	c.App.Ring().Subscribe(func(e app.CallEvent) { got = append(got, e.State) })
	call := func(id string, age time.Duration) {
		s := &chatpb.CallSignal{CallId: id, Kind: chatpb.CallKind_CALL_KIND_INVITE, Coordinator: make([]byte, 32)}
		if err := seen.ChatEvents.Message(chat.Incoming{From: friend, Message: &chatpb.PersonalMessageProto{Call: s}, Stored: time.Now().Add(-age)}); err != nil {
			t.Fatal(err)
		}
	}
	call("call_old", 70*time.Second)
	call("call_new", time.Second)
	if want := []app.CallState{app.CallMissed, app.CallIncoming}; !slices.Equal(got, want) {
		t.Fatalf("%v, want %v", got, want)
	}
}
