package node_test

import (
	"context"
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// With a relay-only route the anchor of an absent contact is not asked for its card at the address the contact signed;
// the DHT is asked instead, and the letter still lies down in the mailbox.
func TestARelayOnlyRouteStillLeavesALetterOnTheAnchorOfAContact(t *testing.T) {
	w := newEntryWorld(t)
	a, b := entryClient(t, w, w.f), entryClient(t, w, w.m)
	var named, asked atomic.Int32
	node.SetAnchorDialHook(a.rt, func(node.BootstrapTarget) node.DialOpt { named.Add(1); return node.DialOpt{} })
	node.SetAnchorLookup(a.rt, func(context.Context, [32]byte) ([]*objects.Card, error) {
		asked.Add(1)
		return []*objects.Card{w.m.publicCard(t)}, nil
	})
	a.rt.SetCallRoute(route.Relay)
	id := sendAway(t, a, b)
	reaches(t, a, id, chat.StateMailbox)
	if named.Load() != 0 || asked.Load() == 0 {
		t.Fatalf("dials at the named address %d, questions to the DHT %d", named.Load(), asked.Load())
	}
}
