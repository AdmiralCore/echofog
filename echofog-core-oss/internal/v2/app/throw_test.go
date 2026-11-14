package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// ---- throws at the speaker in a voice room (MSG-FUN-7) ------------------------------------------------------

// roomWithCall makes a voice room and puts the given members into its call.
func roomWithCall(t *testing.T, w *gWorld, ns []*gNode, id string) app.GroupCallInfo {
	t.Helper()
	ctx := context.Background()
	if _, err := ns[0].app.GroupChannelSave(ctx, id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	c, err := ns[0].app.StartRoomCall(ctx, id, "room")
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	for _, n := range ns[1:] {
		if err := n.app.KeepGroupCallAlive(ctx, id, "room", c.CallID, c.Coordinator); err != nil {
			t.Fatalf("joining the room: %v", err)
		}
	}
	w.drain()
	return c
}

func TestRoomThrowReachesEveryoneInTheCallAndNotTheChat(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)

	evA, stopA := callEvents(alice)
	defer stopA()
	evB, stopB := callEvents(bob)
	defer stopB()

	target := peerOf(bob)
	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, target, "tomato"); err != nil {
		t.Fatalf("throw: %v", err)
	}
	w.drain()
	for name, ev := range map[string]*evLog{"alice": evA, "bob": evB} {
		got := ev.of("callthrow")
		if len(got) != 1 || got[0].Group != id || got[0].Room != "room" || got[0].CallID != c.CallID ||
			got[0].From != alice.nodeHex() || got[0].Throw != "tomato" || got[0].Target != target {
			t.Fatalf("%s: throw events %+v", name, ev.got)
		}
	}
	// a throw is a call event, not a chat message
	for _, n := range ns {
		if got := historyLen(t, n, gref(id, "room")); got != 0 {
			t.Fatalf("a throw reached the chat history: %d", got)
		}
	}
}

func TestRoomThrowIsLimitedToOnePerThreeSecondsPerPerson(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()

	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "tomato"); err != nil {
		t.Fatalf("first throw: %v", err)
	}
	w.drain()
	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "heart"); !errors.Is(err, app.ErrThrowTooFast) {
		t.Fatalf("a second throw at once: %v", err)
	}
	w.drain()
	if got := len(evB.of("callthrow")); got != 1 {
		t.Fatalf("bob saw %d throws, want 1", got)
	}
	// another person is not held back by alice's limit
	if err := carol.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "confetti"); err != nil {
		t.Fatalf("another person's throw: %v", err)
	}
	w.drain()
	if got := len(evB.of("callthrow")); got != 2 {
		t.Fatalf("bob saw %d throws, want 2", got)
	}
	// the same person may throw again after the pause
	w.clk.off.Add(int64(3 * time.Second))
	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "slipper"); err != nil {
		t.Fatalf("a throw after the pause: %v", err)
	}
	w.drain()
	if got := len(evB.of("callthrow")); got != 3 {
		t.Fatalf("bob saw %d throws, want 3", got)
	}
}

func TestRoomThrowsCanBeTurnedOffByARoomModerator(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	evA, stopA := callEvents(alice)
	defer stopA()
	evB, stopB := callEvents(bob)
	defer stopB()
	evC, stopC := callEvents(carol)
	defer stopC()

	// a member who does not moderate the room cannot turn throws off
	if err := bob.app.SetRoomThrows(ctx, id, "room", false); !errors.Is(err, app.ErrNoRight) {
		t.Fatalf("a plain member changed the setting: %v", err)
	}
	if err := alice.app.SetRoomThrows(ctx, id, "room", false); err != nil {
		t.Fatalf("the moderator turned throws off: %v", err)
	}
	w.drain()
	for name, ev := range map[string]*evLog{"alice": evA, "bob": evB, "carol": evC} {
		got := ev.of("callcfg")
		if len(got) != 1 || got[0].Room != "room" || got[0].CallID != c.CallID || got[0].Throws == nil || *got[0].Throws {
			t.Fatalf("%s: room config events %+v", name, ev.got)
		}
	}
	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "tomato"); !errors.Is(err, app.ErrThrowsOff) {
		t.Fatalf("a throw with throws off: %v", err)
	}
	w.drain()
	if got := len(evB.of("callthrow")); got != 0 {
		t.Fatalf("a throw with throws off reached bob: %+v", evB.got)
	}
	// a throw that ignored the setting on its own side is dropped by the room too
	sendCallWire(t, w, alice, bob, `{"v":1,"k":"throw","g":"`+id+`","r":"room","c":"`+c.CallID+`","t":"heart","p":"`+peerOf(bob)+`"}`)
	w.drain()
	if got := len(evB.of("callthrow")); got != 0 {
		t.Fatalf("a throw with throws off reached bob from the wire: %+v", evB.got)
	}
	// the moderator can turn them back on
	if err := alice.app.SetRoomThrows(ctx, id, "room", true); err != nil {
		t.Fatalf("turning throws on: %v", err)
	}
	w.drain()
	evB.got = nil
	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "tomato"); err != nil {
		t.Fatalf("a throw after turning throws on: %v", err)
	}
	w.drain()
	if got := len(evB.of("callthrow")); got != 1 {
		t.Fatalf("bob saw %d throws after they were turned on, want 1: %+v", got, evB.got)
	}
}

func TestRoomThrowFromOutsideTheCallIsRefused(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c := roomWithCall(t, w, []*gNode{alice, bob}, id)
	evB, stop := callEvents(bob)
	defer stop()

	// carol is in the group and may join the room, but she is not in the call
	if err := carol.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "tomato"); !errors.Is(err, app.ErrNoCall) {
		t.Fatalf("a throw from outside the call: %v", err)
	}
	// and a throw announced from outside the call is silence even if it reaches the wire
	sendCallWire(t, w, carol, bob, `{"v":1,"k":"throw","g":"`+id+`","r":"room","c":"`+c.CallID+`","t":"tomato","p":"`+peerOf(bob)+`"}`)
	w.drain()
	if got := len(evB.of("callthrow")); got != 0 {
		t.Fatalf("a throw from outside the call reached bob: %+v", evB.got)
	}
	// an unknown projectile is refused too
	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "anvil"); err == nil {
		t.Fatal("an unknown projectile was accepted")
	}
	// and a target that is not a peer ID is refused
	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, strings.Repeat("z", 64), "tomato"); err == nil {
		t.Fatal("a bad target was accepted")
	}
}
