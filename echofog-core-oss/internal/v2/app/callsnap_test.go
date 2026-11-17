package app_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// The note that a snapshot was taken in the photo booth and the room's switch "snap" (MSG-BOOTH-1,
// docs/protocol/v2/photobooth.md). The picture itself never leaves the device that took it.

func snapWire(id, callID string, tiles int) string {
	return `{"v":1,"k":"snap","g":"` + id + `","r":"room","c":"` + callID + `","e":{"n":` + itoa(tiles) + `}}`
}

func TestASnapNoteReachesTheRoomAsAnEventWithTheTileCount(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	c := roomWithCall(t, w, ns, id)
	evA, stopA := callEvents(alice)
	defer stopA()
	evC, stopC := callEvents(carol)
	defer stopC()
	if err := bob.app.SendRoomSnapNote(context.Background(), id, "room", c.CallID, 6); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for name, ev := range map[string]*evLog{"alice": evA, "carol": evC} {
		got := ev.of("callsnap")
		if len(got) != 1 || got[0].Snap == nil || got[0].Snap.Tiles != 6 || got[0].From != bob.nodeHex() {
			t.Fatalf("%s: %+v", name, ev.got)
		}
	}
}

func TestASnapNoteOutOfBoundsIsDropped(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	for _, bad := range []string{
		snapWire(id, c.CallID, 0), snapWire(id, c.CallID, 37), snapWire(id, c.CallID, -1),
		`{"v":1,"k":"snap","g":"` + id + `","r":"room","c":"` + c.CallID + `"}`,
		`{"v":1,"k":"snap","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":{"n":"6"}}`,
		`{"v":1,"k":"snap","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":{"n":6,"img":"` + string(make([]byte, 600)) + `"}}`,
	} {
		sendCallWire(t, w, alice, bob, bad)
	}
	w.drain()
	if len(evB.of("callsnap")) != 0 {
		t.Fatalf("a note that is out of bounds must be dropped: %+v", evB.got)
	}
	if err := alice.app.SendRoomSnapNote(context.Background(), id, "room", c.CallID, 37); err == nil {
		t.Fatal("the sender refuses more than 36 tiles too")
	}
}

// the receiver is the judge: one snapshot in ten seconds per person in a room
func TestAModifiedClientSendingTenNotesIsDrawnOnceAndAgainAfterTenSeconds(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	for i := 0; i < 10; i++ {
		sendCallWire(t, w, alice, bob, snapWire(id, c.CallID, 4))
	}
	w.drain()
	if got := len(evB.of("callsnap")); got != 1 {
		t.Fatalf("ten notes in one instant drew %d, want 1", got)
	}
	w.clk.off.Add(int64(5 * time.Second))
	sendCallWire(t, w, alice, bob, snapWire(id, c.CallID, 4))
	w.drain()
	if got := len(evB.of("callsnap")); got != 1 {
		t.Fatalf("a note five seconds later is inside the window and must be dropped: %d", got)
	}
	w.clk.off.Add(int64(6 * time.Second))
	sendCallWire(t, w, alice, bob, snapWire(id, c.CallID, 4))
	w.drain()
	if got := len(evB.of("callsnap")); got != 2 {
		t.Fatalf("a note after the window must be drawn: %d", got)
	}
}

func TestTheRoomsSwitchTurnsTheBoothOffAtTheSenderAndAtTheReceiver(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	if err := alice.app.SetRoomSwitch(ctx, id, "room", "snap", false); err != nil {
		t.Fatalf("a moderator turns the booth off: %v", err)
	}
	w.drain()
	if bob.app.RoomSnapsAllowed(id, "room") {
		t.Fatal("the receiver knows the switch")
	}
	if err := bob.app.SendRoomSnapNote(ctx, id, "room", c.CallID, 4); !errors.Is(err, app.ErrSnapsOff) {
		t.Fatalf("the sender is refused with the room's reason: %v", err)
	}
	sendCallWire(t, w, alice, bob, snapWire(id, c.CallID, 4)) // a modified sender
	w.drain()
	if len(evB.of("callsnap")) != 0 {
		t.Fatalf("the receiver drops a note of a type the room has off: %+v", evB.got)
	}
	if err := alice.app.SetRoomSwitch(ctx, id, "room", "snap", true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if !bob.app.RoomSnapsAllowed(id, "room") {
		t.Fatal("turning it on again is seen")
	}
}

func TestAPlainMemberCannotTurnTheBoothOffForTheRoom(t *testing.T) {
	w, ns, id := team(t, 2)
	bob := ns[1]
	_ = roomWithCall(t, w, ns, id)
	if err := bob.app.SetRoomSwitch(context.Background(), id, "room", "snap", false); err == nil {
		t.Fatal("only who moderates the room may turn the booth off")
	}
}

func TestTheBoothGateAnswersForTheCallTheCallLayerIsIn(t *testing.T) {
	w, ns, id := team(t, 2)
	alice := ns[0]
	c := roomWithCall(t, w, ns, id)
	layerID, _ := call.DeriveRoom(c.CallID)
	if !alice.app.RoomSnapsAllowedFor(layerID) {
		t.Fatal("a room that never set the switch allows the booth")
	}
	if err := alice.app.SetRoomSwitch(context.Background(), id, "room", "snap", false); err != nil {
		t.Fatal(err)
	}
	if alice.app.RoomSnapsAllowedFor(layerID) {
		t.Fatal("the gate says no for the room's call")
	}
	if !alice.app.RoomSnapsAllowedFor("a call of two that no group knows") {
		t.Fatal("a call that is no room's has no switch: the booth is allowed")
	}
}

func TestASnapNoteNeverChangesTheLog(t *testing.T) {
	w, ns, id := team(t, 2)
	bob := ns[1]
	c := roomWithCall(t, w, ns, id)
	before := map[string]int{}
	for _, n := range ns {
		before[n.nodeHex()] = historyLen(t, n, gref(id, "room"))*1000 + historyLen(t, n, gref(id, ""))
	}
	if err := bob.app.SendRoomSnapNote(context.Background(), id, "room", c.CallID, 5); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(6 * time.Second))
	for _, n := range ns {
		if got := historyLen(t, n, gref(id, "room"))*1000 + historyLen(t, n, gref(id, "")); got != before[n.nodeHex()] {
			t.Fatalf("a snap note changed the history of %s", n.nodeHex()[:8])
		}
	}
}
