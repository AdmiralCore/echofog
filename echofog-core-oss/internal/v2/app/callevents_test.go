package app_test

import (
	"context"
	"strings"
	"testing"
	"time"
)

// ---- the registry of the ephemeral events of a call (CALL-EVENTS-1) -----------------------------------------
//
// The receiver is the judge: a modified client sends what it likes, and the node that receives it draws
// no more than the rules allow (docs/protocol/v2/call-events.md §3.1).

// hasOff says whether a switch is set, and off.
func hasOff(sw map[string]bool, name string) bool {
	v, ok := sw[name]
	return ok && !v
}

func throwWire(id, callID, target, kind string) string {
	return `{"v":1,"k":"throw","g":"` + id + `","r":"room","c":"` + callID + `","t":"` + kind + `","p":"` + target + `"}`
}

func TestCallEventOfAnUnknownTypeIsIgnored(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	// a type a newer client has and this one has not: not drawn, not refused, not in the chat
	sendCallWire(t, w, alice, bob, `{"v":1,"k":"doodle9","g":"`+id+`","r":"room","c":"`+c.CallID+`","e":{"x":1}}`)
	// a type that is in the registry but with a payload its decoder refuses
	sendCallWire(t, w, alice, bob, throwWire(id, c.CallID, peerOf(bob), "anvil"))
	sendCallWire(t, w, alice, bob, throwWire(id, c.CallID, "nothex", "tomato"))
	w.drain()
	if len(evB.got) != 0 {
		t.Fatalf("an event the registry does not know reached the screen: %+v", evB.got)
	}
	// and the call goes on working afterwards
	if err := alice.app.ThrowRoomReaction(context.Background(), id, "room", c.CallID, peerOf(bob), "tomato"); err != nil {
		t.Fatalf("a throw after junk: %v", err)
	}
	w.drain()
	if got := len(evB.of("callthrow")); got != 1 {
		t.Fatalf("bob saw %d throws, want 1", got)
	}
}

func TestAModifiedClientSendingTenTimesTheRateDrawsAtMostTheRate(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	evB, stop := callEvents(bob)
	defer stop()
	// ten raw throws from one sender in the same instant: the receiver draws the rate of the type, one
	for i := 0; i < 10; i++ {
		sendCallWire(t, w, alice, bob, throwWire(id, c.CallID, peerOf(bob), "confetti"))
	}
	w.drain()
	if got := len(evB.of("callthrow")); got != 1 {
		t.Fatalf("ten throws in one instant drew %d, want 1", got)
	}
	// after the window one more is drawn: the counter is not a ban
	w.clk.off.Add(int64(3 * time.Second))
	sendCallWire(t, w, alice, bob, throwWire(id, c.CallID, peerOf(bob), "confetti"))
	w.drain()
	if got := len(evB.of("callthrow")); got != 2 {
		t.Fatalf("after the window bob saw %d, want 2", got)
	}
}

func TestACallEventFromANonMemberOfTheCallIsDropped(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	c := roomWithCall(t, w, []*gNode{alice, bob}, id)
	evB, stop := callEvents(bob)
	defer stop()
	// carol is in the group, not in the call: her throw, her room setting and her announcement with
	// switches are silence
	sendCallWire(t, w, carol, bob, throwWire(id, c.CallID, peerOf(bob), "tomato"))
	sendCallWire(t, w, carol, bob, `{"v":1,"k":"rcfg","g":"`+id+`","r":"room","c":"`+c.CallID+`","s":{"throw":false}}`)
	w.drain()
	if len(evB.got) != 0 {
		t.Fatalf("events of a non-member reached the screen: %+v", evB.got)
	}
	if sw := bob.app.RoomSwitches(id, "room"); len(sw) != 0 {
		t.Fatalf("a non-member changed the room's switches: %+v", sw)
	}
}

func TestAPlainMemberCannotSetTheSwitchesOfARoom(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	c := roomWithCall(t, w, ns, id)
	evC, stop := callEvents(carol)
	defer stop()
	// bob is a member of the call but does not moderate the room: neither the kind nor the legacy kind
	// nor a switch carried by his keep-alive changes anything
	sendCallWire(t, w, bob, carol, `{"v":1,"k":"rcfg","g":"`+id+`","r":"room","c":"`+c.CallID+`","s":{"throw":false}}`)
	sendCallWire(t, w, bob, carol, `{"v":1,"k":"tcfg","g":"`+id+`","r":"room","c":"`+c.CallID+`","x":false}`)
	sendCallWire(t, w, bob, carol, `{"v":1,"k":"alive","g":"`+id+`","r":"room","c":"`+c.CallID+`","o":"`+alice.nodeHex()+`","s":{"throw":false}}`)
	w.drain()
	if len(evC.of("callcfg")) != 0 {
		t.Fatalf("a plain member changed the room's switches: %+v", evC.got)
	}
	if sw := carol.app.RoomSwitches(id, "room"); hasOff(sw, "throw") {
		t.Fatalf("the switch is off after a plain member's word: %+v", sw)
	}
	sendCallWire(t, w, alice, carol, throwWire(id, c.CallID, peerOf(carol), "heart"))
	w.drain()
	if got := len(evC.of("callthrow")); got != 1 {
		t.Fatalf("carol saw %d throws, want 1", got)
	}
}

func TestAMemberWhoEntersLateSeesTheSwitchesOfTheRoom(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c := roomWithCall(t, w, []*gNode{alice, bob}, id)
	// the moderator turns throws off while carol is not in the call
	if err := alice.app.SetRoomThrows(ctx, id, "room", false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	evC, stop := callEvents(carol)
	defer stop()
	// carol enters the room afterwards
	if err := carol.app.KeepGroupCallAlive(ctx, id, "room", c.CallID, c.Coordinator); err != nil {
		t.Fatal(err)
	}
	w.drain()
	sw := carol.app.RoomSwitches(id, "room")
	if !hasOff(sw, "throw") {
		t.Fatalf("carol did not learn that throws are off when she entered: %+v (events %+v)", sw, evC.got)
	}
	if got := evC.of("callcfg"); len(got) == 0 || got[len(got)-1].Throws == nil || *got[len(got)-1].Throws {
		t.Fatalf("carol's screen was not told: %+v", evC.got)
	}
	// and the throw that a client that ignores the setting sends her is dropped by her own node
	sendCallWire(t, w, bob, carol, throwWire(id, c.CallID, peerOf(carol), "tomato"))
	w.drain()
	if got := len(evC.of("callthrow")); got != 0 {
		t.Fatalf("a throw reached carol although throws are off: %+v", evC.got)
	}
}

func TestANodeThatRestartedInARoomLearnsTheSwitchesFromTheKeepAlive(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	if err := alice.app.SetRoomThrows(ctx, id, "room", false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if sw := bob.app.RoomSwitches(id, "room"); !hasOff(sw, "throw") {
		t.Fatalf("bob did not hear the setting: %+v", sw)
	}
	// bob forgets everything about calls, as a restart does, and the call is announced to him again
	bob.app.ForgetGroupCalls()
	w.clk.off.Add(int64(50 * time.Second))
	w.drain()
	if err := alice.app.KeepGroupCallAlive(ctx, id, "room", c.CallID, c.Coordinator); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if sw := bob.app.RoomSwitches(id, "room"); !hasOff(sw, "throw") {
		// the keep-alive of a moderator carries the switches; a node that does not know the call yet
		// takes the call from the announcement and the switches with it
		t.Fatalf("bob still thinks throws are on after the moderator's keep-alive: %+v", sw)
	}
}

func TestACallEventNeverChangesTheLog(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c := roomWithCall(t, w, ns, id)
	before := map[string]int{}
	refs := func(n *gNode) map[string]int {
		return map[string]int{
			"room": historyLen(t, n, gref(id, "room")),
			"main": historyLen(t, n, gref(id, "")),
		}
	}
	for _, n := range ns {
		before[n.nodeHex()] = refs(n)["room"]*1000 + refs(n)["main"]
	}
	// every kind of event the registry has: a throw, a setting, a setting back
	if err := alice.app.ThrowRoomReaction(ctx, id, "room", c.CallID, peerOf(bob), "tomato"); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.SetRoomThrows(ctx, id, "room", false); err != nil {
		t.Fatal(err)
	}
	if err := alice.app.SetRoomThrows(ctx, id, "room", true); err != nil {
		t.Fatal(err)
	}
	sendCallWire(t, w, carol, bob, throwWire(id, c.CallID, peerOf(bob), "heart"))
	w.drain()
	for _, n := range ns {
		if got := refs(n)["room"]*1000 + refs(n)["main"]; got != before[n.nodeHex()] {
			t.Fatalf("a call event changed the history of %s: %d -> %d", n.nodeHex()[:8], before[n.nodeHex()], got)
		}
		// nor does the event show in the list of chats as a last message
		convs, err := n.app.Conversations()
		if err != nil {
			t.Fatal(err)
		}
		for _, cv := range convs {
			if cv.Last != nil && strings.Contains(cv.Last.Text, "fogcall2") {
				t.Fatalf("a call event is the last message of a chat: %+v", cv.Last)
			}
		}
	}
}

func TestARoomSwitchOfAnUnknownNameIsIgnored(t *testing.T) {
	w, ns, id := team(t, 2)
	alice, bob := ns[0], ns[1]
	c := roomWithCall(t, w, ns, id)
	sendCallWire(t, w, alice, bob, `{"v":1,"k":"rcfg","g":"`+id+`","r":"room","c":"`+c.CallID+`","s":{"no-such-thing":false,"throw":false}}`)
	w.drain()
	sw := bob.app.RoomSwitches(id, "room")
	if _, ok := sw["no-such-thing"]; ok {
		t.Fatalf("a switch the registry does not know was kept: %+v", sw)
	}
	if !hasOff(sw, "throw") {
		t.Fatalf("the known switch of the same message was not applied: %+v", sw)
	}
}
