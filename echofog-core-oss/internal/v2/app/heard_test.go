package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A contact added from this side alone has said nothing: it is not one to look for on the local network
// (auto-lan.md §2). One that wrote has.
func TestHeardNamesTheContactsThatSaidSomething(t *testing.T) {
	net, a, b := newChatPair(t)
	a.befriend(t, b)
	if got := a.app.Heard(); got[b.nodeHex()] {
		t.Fatalf("b said nothing: %v", got)
	}
	if _, err := a.app.ChatSend(context.Background(), dm(b.nodeHex()), app.SendReq{Text: "здравствуйте"}); err != nil {
		t.Fatal(err)
	}
	net.drain(t)
	if got := a.app.Heard(); got[b.nodeHex()] {
		t.Fatalf("what a wrote is no word of b: %v", got)
	}
	if err := b.app.AcceptRequest(a.nodeHex(), ""); err != nil {
		t.Fatal(err)
	}
	if got := b.app.Heard(); !got[a.nodeHex()] {
		t.Fatalf("a wrote to b: %v", got)
	}
}
