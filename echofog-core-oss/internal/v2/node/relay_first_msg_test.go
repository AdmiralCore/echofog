package node_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/call/route"
	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// Both ends keep calls on relays only, the DHT holds nothing about either, and a session through a relay is open
// by the contact link: the first message goes over that session, whoever of the two writes it.
func TestTheFirstMessageUnderARelayOnlyRouteGoesOverTheRelayedSession(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("takes real seconds")
	}
	var mu sync.Mutex
	got := map[string]bool{}
	hears := func(cfg *node.Config) {
		cfg.ChatEvents = chat.Events{Message: func(in chat.Incoming) error {
			mu.Lock()
			got[in.Message.Text] = true
			mu.Unlock()
			return nil
		}}
	}
	relay := newReachRelay(t, nil)
	owner, guest := reachClientWith(t, hears), reachClientWith(t, hears)
	owner.rt.SetCallRoute(route.Relay)
	guest.rt.SetCallRoute(route.Relay)
	owner.join(t, relay)
	guest.join(t, relay)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	link, _, err := owner.rt.ReachLink(ctx)
	if err != nil {
		t.Fatal(err)
	}
	card, secret := openLink(t, link)
	if _, _, err := guest.rt.Session(ctx, owner.id.DeviceID, node.DialOpt{Card: card, AccessSecret: secret, Explicit: true}); err != nil {
		t.Fatalf("dial through a relay: %v", err)
	}
	send := func(from, to *reachClient, text string) {
		t.Helper()
		if _, err := from.rt.Chat().Send(ctx, [32]byte(to.id.NodeID), &chatpb.PersonalMessageProto{Text: text, Timestamp: time.Now().Unix()}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, 5*time.Second, "arrived: "+text, func() bool {
			mu.Lock()
			defer mu.Unlock()
			return got[text]
		})
	}
	send(guest, owner, "from the one who opened the link")
	send(owner, guest, "from the one who gave it")
}
