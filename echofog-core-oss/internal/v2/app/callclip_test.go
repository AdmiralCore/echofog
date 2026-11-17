package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// The note that a clip was cut and the room's switch "clip" (MSG-REWIND-1b, docs/protocol/v2/rewind.md).

func clipWire(id, callID, stream string, n int) string {
	return `{"v":1,"k":"clip","g":"` + id + `","r":"room","c":"` + callID + `","e":{"s":"` + stream + `","n":` + itoa(n) + `}}`
}

func TestAClipNoteReachesTheRoomAsAnEventWithTheStreamAndTheLength(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	c := roomWithCall(t, w, ns, id)
	evA, stopA := callEvents(alice)
	defer stopA()
	evC, stopC := callEvents(carol)
	defer stopC()
	if err := bob.app.SendRoomClipNote(context.Background(), id, "room", c.CallID, "screen_a", 20); err != nil {
		t.Fatal(err)
	}
	w.drain()
	for name, ev := range map[string]*evLog{"alice": evA, "carol": evC} {
		got := ev.of("callclip")
		if len(got) != 1 || got[0].Clip == nil || got[0].Clip.Stream != "screen_a" || got[0].Clip.Seconds != 20 || got[0].From != bob.nodeHex() {
			t.Fatalf("%s: %+v", name, ev.got)
		}
	}
}

func TestAClipNoteOutOfBoundsIsDropped(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	for _, bad := range []string{
		clipWire(id, c.CallID, "s", 0), clipWire(id, c.CallID, "s", 31), clipWire(id, c.CallID, "s", -1),
		clipWire(id, c.CallID, "", 5), clipWire(id, c.CallID, strings.Repeat("x", 65), 5),
		`{"v":1,"k":"clip","g":"` + id + `","r":"room","c":"` + c.CallID + `"}`,
		`{"v":1,"k":"clip","g":"` + id + `","r":"room","c":"` + c.CallID + `","e":{"s":"a\nb","n":5}}`,
	} {
		sendCallWire(t, w, alice, bob, bad)
	}
	w.drain()
	if len(evB.of("callclip")) != 0 {
		t.Fatalf("a note that is out of bounds must be dropped: %+v", evB.got)
	}
	if err := alice.app.SendRoomClipNote(context.Background(), id, "room", c.CallID, "s", 31); err == nil {
		t.Fatal("the sender refuses a length above 30 s too")
	}
}

func TestAModifiedClientSendingTenNotesIsDrawnOnce(t *testing.T) { // the receiver is the judge
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	for i := 0; i < 10; i++ {
		sendCallWire(t, w, alice, bob, clipWire(id, c.CallID, "s", 10))
	}
	w.drain()
	if got := len(evB.of("callclip")); got != 1 {
		t.Fatalf("ten notes in one instant drew %d, want 1", got)
	}
}

func TestTheRoomsSwitchTurnsClipsOffAtTheSenderAndAtTheReceiver(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	if err := alice.app.SetRoomSwitch(ctx, id, "room", "clip", false); err != nil {
		t.Fatalf("a moderator turns clips off: %v", err)
	}
	w.drain()
	if bob.app.RoomClipsAllowed(id, "room") {
		t.Fatal("the receiver knows the switch")
	}
	if err := bob.app.SendRoomClipNote(ctx, id, "room", c.CallID, "s", 10); !errors.Is(err, app.ErrClipsOff) {
		t.Fatalf("the sender is refused with the room's reason: %v", err)
	}
	sendCallWire(t, w, alice, bob, clipWire(id, c.CallID, "s", 10)) // a modified sender
	w.drain()
	if len(evB.of("callclip")) != 0 {
		t.Fatalf("the receiver drops a note of a type the room has off: %+v", evB.got)
	}
	if err := alice.app.SetRoomSwitch(ctx, id, "room", "clip", true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if !bob.app.RoomClipsAllowed(id, "room") {
		t.Fatal("turning it on again is seen")
	}
}

func TestAPlainMemberCannotTurnClipsOffForTheRoom(t *testing.T) {
	w, ns, id := team(t, 2)
	bob := ns[1]
	_ = roomWithCall(t, w, ns, id)
	if err := bob.app.SetRoomSwitch(context.Background(), id, "room", "clip", false); err == nil {
		t.Fatal("only who moderates the room may turn clips off")
	}
}

// The call layer asks the app, by the id it knows the call by, whether clips are allowed: that is the gate the
// node puts on the export.
func TestTheGateAnswersForTheCallTheCallLayerIsIn(t *testing.T) {
	w, ns, id := team(t, 2)
	alice := ns[0]
	c := roomWithCall(t, w, ns, id)
	layerID, _ := call.DeriveRoom(c.CallID)
	if !alice.app.RoomClipsAllowedFor(layerID) {
		t.Fatal("a room that never set the switch allows clips")
	}
	if err := alice.app.SetRoomSwitch(context.Background(), id, "room", "clip", false); err != nil {
		t.Fatal(err)
	}
	if alice.app.RoomClipsAllowedFor(layerID) {
		t.Fatal("the gate says no for the room's call")
	}
	if !alice.app.RoomClipsAllowedFor("a call of two that no group knows") {
		t.Fatal("a call that is no room's has no switch: clips are allowed")
	}
}

func TestAClipNoteNeverChangesTheLog(t *testing.T) {
	w, ns, id := team(t, 2)
	bob := ns[1]
	c := roomWithCall(t, w, ns, id)
	before := map[string]int{}
	for _, n := range ns {
		before[n.nodeHex()] = historyLen(t, n, gref(id, "room"))*1000 + historyLen(t, n, gref(id, ""))
	}
	if err := bob.app.SendRoomClipNote(context.Background(), id, "room", c.CallID, "s", 12); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.clk.off.Add(int64(6 * time.Second))
	for _, n := range ns {
		if got := historyLen(t, n, gref(id, "room"))*1000 + historyLen(t, n, gref(id, "")); got != before[n.nodeHex()] {
			t.Fatalf("a clip note changed the history of %s", n.nodeHex()[:8])
		}
	}
}
