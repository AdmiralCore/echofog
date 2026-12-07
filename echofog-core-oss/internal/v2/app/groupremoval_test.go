package app_test

import (
	"context"
	"testing"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// GROUP-REMOVAL-SECRECY-1: a banned member gets nothing new of the group, not even a request back for
// an event it pushes before it learns of the ban.
func TestNothingOfTheGroupIsSentToABannedMember(t *testing.T) {
	w, ns, id := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	w.drop = func(l gLetter) bool { return l.to == carol.node } // carol does not hear of the ban
	if err := alice.app.GroupRemove(ctx, id, carol.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.mu.Lock()
	mark := len(w.sentLog)
	w.mu.Unlock()
	for _, n := range []*gNode{alice, bob, carol} { // carol still thinks it is in and writes
		if _, err := n.app.ChatSend(ctx, gref(id, ""), app.SendReq{Text: "после бана"}); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, l := range w.sentLog[mark:] {
		if l.to == carol.node {
			t.Errorf("sent to the banned member: event %d bytes, sync %d bytes", len(l.pm.GetConvEvent()), len(l.pm.GetConvSync()))
		}
	}
}

// The call of a voice room asks the group at every join, and a removal takes the member out of it.
func TestARemovedMemberIsNotLetIntoTheCallOfTheGroup(t *testing.T) {
	w, ns, id := doorTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	devices := map[types.PeerID][32]byte{doorPeerOf(bob): bob.node, doorPeerOf(carol): carol.node}
	alice.app.SetDoorDeviceNode(func(p types.PeerID) ([32]byte, bool) { n, ok := devices[p]; return n, ok })
	calls := &fakeDoorCalls{}
	alice.app.SetDoorCalls(calls)
	c, err := alice.app.StartRoomCall(ctx, id, "room")
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	room, _ := call.DeriveRoom(c.CallID)
	if calls.gate == nil {
		t.Fatal("the call layer has no gate of members")
	}
	if !calls.gate(room, doorPeerOf(carol)) || !calls.gate(room, doorPeerOf(bob)) {
		t.Fatal("a member is not let into the call")
	}
	if err := alice.app.GroupRemove(ctx, id, carol.nodeHex(), true); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if calls.gate(room, doorPeerOf(carol)) {
		t.Fatal("a banned member is let into the call")
	}
	if !calls.gate(room, doorPeerOf(bob)) {
		t.Fatal("the member that stays is not let in")
	}
	if calls.gate(room, types.PeerID{9}) {
		t.Fatal("a device of no known account is let into the call of a group")
	}
	if !calls.gate("another-call", doorPeerOf(carol)) {
		t.Fatal("a call that is no group's is not the group's to refuse")
	}
	if !calls.gone(room, doorPeerOf(carol)) || calls.gone(room, doorPeerOf(bob)) {
		t.Fatal("the banned member alone is known to be gone")
	}
	if calls.gone(room, types.PeerID{9}) || calls.gone("another-call", doorPeerOf(carol)) {
		t.Fatal("what is not known is not said to be gone")
	}
	calls.mu.Lock()
	defer calls.mu.Unlock()
	for _, r := range calls.evicted {
		if r == room {
			return
		}
	}
	t.Fatalf("the call was not read again after the ban: %v", calls.evicted)
}
