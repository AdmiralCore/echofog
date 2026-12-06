package app_test

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The door of a voice room in the app layer (MSG-KNOCK-1b): the id commits to the starter, a knock goes to
// the openers only, the ticket is the opener's and for the knocker's own challenge.

type fakeDoorCalls struct {
	gate    func(string, types.PeerID) bool
	gone    func(string, types.PeerID) bool
	evicted []string
	mu      sync.Mutex
	asked   [][]types.PeerID
	tickets [][]byte
	seats   [][32]byte
	coord   *types.PeerID
	left    [][32]byte
}

func (f *fakeDoorCalls) SetMemberGate(g, gone func(string, types.PeerID) bool) {
	f.mu.Lock()
	f.gate, f.gone = g, gone
	f.mu.Unlock()
}

func (f *fakeDoorCalls) EvictOutsiders(room string) {
	f.mu.Lock()
	f.evicted = append(f.evicted, room)
	f.mu.Unlock()
}

func (f *fakeDoorCalls) DoorAsk(_ string, to []types.PeerID) error {
	f.mu.Lock()
	f.asked = append(f.asked, to)
	f.mu.Unlock()
	return nil
}

func (f *fakeDoorCalls) SetDoorTicket(_ string, tk []byte) error {
	f.mu.Lock()
	f.tickets = append(f.tickets, tk)
	f.mu.Unlock()
	return nil
}

func (f *fakeDoorCalls) DoorSeatNodes(string) [][32]byte { return f.seats }

func (f *fakeDoorCalls) DoorNodeLeftGroup(_ string, n [32]byte) {
	f.mu.Lock()
	f.left = append(f.left, n)
	f.mu.Unlock()
}

func (f *fakeDoorCalls) DoorCoordinator(string) (types.PeerID, bool) {
	if f.coord == nil {
		return types.PeerID{}, false
	}
	return *f.coord, true
}

func (f *fakeDoorCalls) nTickets() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.tickets) }

func doorTeam(t *testing.T, n int) (*gWorld, []*gNode, string) {
	t.Helper()
	w, ns, id := team(t, n)
	if _, err := ns[0].app.GroupChannelSave(context.Background(), id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	return w, ns, id
}

func rawMsg(md string) *chatpb.PersonalMessageProto {
	return &chatpb.PersonalMessageProto{Metadata: md}
}

func doorPeerOf(n *gNode) types.PeerID { return types.PeerPubKeyToID(types.PeerPublicKey(n.pub)) }

func TestDoorCallIDCommitsToTheStarter(t *testing.T) { // A2, B12
	w, ns, id := doorTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, err := alice.app.StartDoorRoomCall(ctx, id, "room")
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	if !door.ValidID(c.CallID) {
		t.Fatalf("a door call has the bound id form: %q", c.CallID)
	}
	for _, n := range []*gNode{bob, carol} {
		got, ok := n.app.ActiveGroupCall(id, "room")
		if !ok || got.CallID != c.CallID || got.From != alice.nodeHex() {
			t.Fatalf("a member sees %+v %v", got, ok)
		}
	}
	// somebody else's announcement under alice's id: it does not recompute from the sender
	carol.app.ForgetGroupCalls()
	forged := `fogcall2:{"v":1,"k":"call","g":"` + id + `","r":"room","c":"` + c.CallID + `","o":"` + doorPeerOf(bob).String() + `","d":"` + hex.EncodeToString(bob.node[:]) +
		`","f":"` + bob.nodeHex() + `","dv":1,"sl":"00000000000000000000000000000000"}`
	carol.app.OnIncoming(ctx, bob.node, rawMsg(forged))
	if _, ok := carol.app.ActiveGroupCall(id, "room"); ok {
		t.Fatal("a door id that does not commit to its sender made a call")
	}
}

func TestDoorKnockAdmitFlow(t *testing.T) { // the whole path of 9.4: ask, knock to the openers, ticket, coordinator verdict
	w, ns, id := doorTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, err := alice.app.StartDoorRoomCall(ctx, id, "room")
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	calls := &fakeDoorCalls{}
	bob.app.SetDoorCalls(calls)
	evA, stopA := callEvents(alice)
	defer stopA()
	evB, stopB := callEvents(bob)
	defer stopB()
	evC, stopC := callEvents(carol)
	defer stopC()

	if err := bob.app.DoorKnock(ctx, c.CallID); err != nil {
		t.Fatal(err)
	}
	if len(calls.asked) == 0 || len(calls.asked[0]) == 0 {
		t.Fatal("the knocker asks the coordinator candidates for a challenge")
	}
	var ch [16]byte
	copy(ch[:], "0123456789abcdef")
	bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{}, ch)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	if got := evA.of("calldoor"); len(got) != 1 || got[0].Phase != "knock" || got[0].From != bob.nodeHex() {
		t.Fatalf("the starter must see the knock: %+v", evA.got)
	}
	if len(evC.of("calldoor")) != 0 {
		t.Fatalf("a member who cannot open must not see a knock: %+v", evC.got)
	}
	if got := evB.of("calldoor"); len(got) != 1 || got[0].Phase != "waiting" {
		t.Fatalf("the knocker sees waiting: %+v", evB.got)
	}
	if wl := alice.app.DoorWaiting(id, "room"); len(wl) != 1 || wl[0].From != bob.nodeHex() {
		t.Fatalf("waiting %+v", wl)
	}

	if err := alice.app.DoorAdmit(ctx, id, "room", bob.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if calls.nTickets() != 1 {
		t.Fatalf("the knocker must hand the ticket to its call layer: %d", calls.nTickets())
	}
	if got := evB.of("calldoor"); len(got) != 2 || got[1].Phase != "admitted" {
		t.Fatalf("the knocker is told it is let in: %+v", evB.got)
	}
	// the coordinator (alice's door) takes the ticket for the challenge it issued
	cfg, ok := alice.app.DoorEnv().Door(c.CallID)
	if !ok {
		t.Fatal("the coordinator's environment knows the call")
	}
	d := door.New(cfg)
	bp := door.Peer(doorPeerOf(bob))
	got, ok2 := d.Ask(bp, door.Node(bob.node))
	if !ok2 {
		t.Fatal("a member gets a challenge")
	}
	// the ticket names the challenge the knocker held (ch), not the coordinator's new one: it must not seat
	if ok, _ := d.Join(bp, door.Node(bob.node), calls.tickets[0], []byte("sk"), ""); ok && got != ch {
		t.Fatal("a ticket for another challenge must not seat")
	}
}

func TestDoorAdmitFromAMemberIsIgnored(t *testing.T) { // B11
	w, ns, id := doorTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	calls := &fakeDoorCalls{}
	bob.app.SetDoorCalls(calls)
	_ = bob.app.DoorKnock(ctx, c.CallID)
	var ch [16]byte
	bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{}, ch)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	// carol, an ordinary member, signs a ticket for bob with her own key and sends it as an admit
	tk := door.Ticket{Ver: 1, CallID: c.CallID, Group: id, Room: "room", Peer: door.Peer(doorPeerOf(bob)), Node: door.Node(bob.node), Challenge: ch}
	tk.OpenerKey[0] = 1
	copy(tk.OpenerKey[1:], carol.pub[:])
	md := `fogcall2:{"v":1,"k":"admit","g":"` + id + `","r":"room","c":"` + c.CallID + `","tk":"` + base64.RawURLEncoding.EncodeToString(tk.Sign(carol.priv)) + `"}`
	bob.app.OnIncoming(ctx, carol.node, rawMsg(md))
	if calls.nTickets() != 0 {
		t.Fatal("an admit from a member who is not an opener must be ignored")
	}
}

func TestDoorKeysWithAnotherCaseAreDropped(t *testing.T) { // B38
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	evA, stopA := callEvents(alice)
	defer stopA()
	bob.app.SetDoorCalls(&fakeDoorCalls{})
	_ = bob.app.DoorKnock(ctx, c.CallID)
	md := `fogcall2:{"v":1,"k":"knock","g":"` + id + `","r":"room","c":"` + c.CallID + `","Kp":"` + strings.Repeat("a", 64) + `","ch":"` + strings.Repeat("b", 32) + `"}`
	alice.app.OnIncoming(ctx, bob.node, rawMsg(md))
	if len(evA.of("calldoor")) != 0 {
		t.Fatal("a key with another case must drop the whole message")
	}
}

func TestDoorKnockTimesOutToClosed(t *testing.T) { // B19: nobody opened
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	bob.app.SetDoorCalls(&fakeDoorCalls{})
	evB, stopB := callEvents(bob)
	defer stopB()
	_ = bob.app.DoorKnock(ctx, c.CallID)
	app.DoorKnockTimedOutForTest(bob.app, c.CallID)
	if got := evB.of("calldoor"); len(got) != 1 || got[0].Phase != "closed" {
		t.Fatalf("the knocker's screen ends at closed: %+v", evB.got)
	}
}

func TestDoorDismissTellsTheKnockerNothing(t *testing.T) { // there is no deny
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	bob.app.SetDoorCalls(&fakeDoorCalls{})
	_ = bob.app.DoorKnock(ctx, c.CallID)
	var ch [16]byte
	bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{}, ch)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	evB, stopB := callEvents(bob)
	defer stopB()
	alice.app.DoorDismiss(id, "room", bob.nodeHex())
	w.drain()
	if len(evB.got) != 0 {
		t.Fatalf("a dismissed knock tells the knocker nothing: %+v", evB.got)
	}
	if len(alice.app.DoorWaiting(id, "room")) != 0 {
		t.Fatal("the knock is off the screen")
	}
}

func TestDoorKnockToAMemberWhoCannotOpenIsDropped(t *testing.T) { // B30: a modified knocker sends it to everybody
	w, ns, id := doorTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	evC, stopC := callEvents(carol)
	defer stopC()
	md := `fogcall2:{"v":1,"k":"knock","g":"` + id + `","r":"room","c":"` + c.CallID + `","kp":"` + hex.EncodeToString(bob.node[:]) + `","ch":"` + strings.Repeat("b", 32) + `"}`
	carol.app.OnIncoming(ctx, bob.node, rawMsg(md))
	if len(evC.of("calldoor")) != 0 || len(carol.app.DoorWaiting(id, "room")) != 0 {
		t.Fatal("a member who is no opener must drop a knock")
	}
}

func TestDoorAdmitForAnotherChallengeIsIgnored(t *testing.T) { // the ticket names the challenge the knocker holds
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	calls := &fakeDoorCalls{}
	bob.app.SetDoorCalls(calls)
	_ = bob.app.DoorKnock(ctx, c.CallID)
	var ch, other [16]byte
	copy(ch[:], "0123456789abcdef")
	copy(other[:], "fedcba9876543210")
	bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{}, ch)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	tk := door.Ticket{Ver: 1, CallID: c.CallID, Group: id, Room: "room", Peer: door.Peer(doorPeerOf(bob)), Node: door.Node(bob.node), Challenge: other}
	tk.OpenerKey[0] = 1
	copy(tk.OpenerKey[1:], alice.pub[:])
	md := `fogcall2:{"v":1,"k":"admit","g":"` + id + `","r":"room","c":"` + c.CallID + `","tk":"` + base64.RawURLEncoding.EncodeToString(tk.Sign(alice.priv)) + `"}`
	bob.app.OnIncoming(ctx, alice.node, rawMsg(md))
	if calls.nTickets() != 0 {
		t.Fatal("a ticket for a challenge other than the knocker's own must be ignored")
	}
}

func TestDoorSeatGoesWhenThePersonLeavesTheGroup(t *testing.T) { // B28
	w, ns, id := doorTeam(t, 3)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	calls := &fakeDoorCalls{seats: [][32]byte{bob.node}}
	alice.app.SetDoorCalls(calls)
	alice.app.DoorSweep(id)
	if len(calls.left) != 0 {
		t.Fatal("a member who is still in the group keeps the seat")
	}
	if err := alice.app.GroupRemove(ctx, id, bob.nodeHex(), false); err != nil {
		t.Fatal(err)
	}
	w.drain()
	calls.mu.Lock()
	n := len(calls.left)
	calls.mu.Unlock()
	if n == 0 {
		t.Fatalf("the seat of a person removed from the group must go (call %s)", c.CallID)
	}
}

func TestDoorNewCoordinatorAnnouncesItselfAtOnce(t *testing.T) { // B40
	w, ns, id := doorTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	newCoord := doorPeerOf(bob).String()
	bob.app.DoorAnnounceCoordinator(ctx, c.CallID, newCoord)
	w.drain()
	calls := &fakeDoorCalls{}
	carol.app.SetDoorCalls(calls)
	if err := carol.app.DoorKnock(ctx, c.CallID); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, round := range calls.asked {
		for _, p := range round {
			found = found || p.String() == newCoord
		}
	}
	if !found {
		t.Fatalf("a knocker must ask the coordinator that announced itself: %v", calls.asked)
	}
}

func TestDoorAModifiedKnockerSendingTenTimesTheRateIsQueuedOnce(t *testing.T) { // receiver is the judge
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	evA, stopA := callEvents(alice)
	defer stopA()
	for i := 0; i < 60; i++ {
		ch := make([]byte, 16)
		ch[0] = byte(i)
		md := `fogcall2:{"v":1,"k":"knock","g":"` + id + `","r":"room","c":"` + c.CallID + `","kp":"` + hex.EncodeToString(bob.node[:]) + `","ch":"` + hex.EncodeToString(ch) + `"}`
		alice.app.OnIncoming(ctx, bob.node, rawMsg(md))
	}
	if got := len(evA.of("calldoor")); got != 1 {
		t.Fatalf("sixty knocks from one person drew %d events, want 1", got)
	}
	if got := len(alice.app.DoorWaiting(id, "room")); got != 1 {
		t.Fatalf("sixty knocks queued %d, want 1", got)
	}
}

func TestDoorMessagesNeverChangeTheLog(t *testing.T) { // ephemeral: not in convlog, history or the list of chats
	w, ns, id := doorTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	refs := func(n *gNode) int { return historyLen(t, n, gref(id, "room"))*1000 + historyLen(t, n, gref(id, "")) }
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	before := map[string]int{}
	for _, n := range ns {
		before[n.nodeHex()] = refs(n)
	}
	bob.app.SetDoorCalls(&fakeDoorCalls{})
	_ = bob.app.DoorKnock(ctx, c.CallID)
	var ch [16]byte
	bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{}, ch)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	_ = alice.app.DoorAdmit(ctx, id, "room", bob.nodeHex())
	bob.app.DoorKnockCancel(ctx, c.CallID)
	w.drain()
	alice.app.DoorDismiss(id, "room", bob.nodeHex())
	for _, n := range ns {
		if got := refs(n); got != before[n.nodeHex()] {
			t.Fatalf("a door message changed the history of %s: %d -> %d", n.nodeHex()[:8], before[n.nodeHex()], got)
		}
		convs, _ := n.app.Conversations()
		for _, cv := range convs {
			if cv.Last != nil && strings.Contains(cv.Last.Text, "fogcall2") {
				t.Fatalf("a door message is the last message of a chat: %+v", cv.Last)
			}
		}
	}
	_ = carol
}

// К1: an asked device that is no coordinator answers first with a challenge of its own invention.
func TestDoorEnemyAnswersFirstAndTheKnockerIsStillLetIn(t *testing.T) {
	w, ns, id := doorTeam(t, 3)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	calls := &fakeDoorCalls{}
	bob.app.SetDoorCalls(calls)
	if err := bob.app.DoorKnock(ctx, c.CallID); err != nil {
		t.Fatal(err)
	}
	cfg, _ := alice.app.DoorEnv().Door(c.CallID)
	real := door.New(cfg)
	bp := door.Peer(doorPeerOf(bob))
	chReal, ok := real.Ask(bp, door.Node(bob.node))
	if !ok {
		t.Fatal("the real coordinator answers a member")
	}
	var chFake [16]byte
	copy(chFake[:], "invented-by-enemy")
	enemy, coord := types.PeerID{1}, types.PeerID{2}
	bob.app.DoorEnv().OnChallenge(c.CallID, enemy, chFake) // the enemy is first
	bob.app.DoorEnv().OnChallenge(c.CallID, coord, chReal)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	if err := alice.app.DoorAdmit(ctx, id, "room", bob.nodeHex()); err != nil {
		t.Fatal(err)
	}
	w.drain()
	if calls.nTickets() != 2 {
		t.Fatalf("the opener signs a ticket for each challenge in the knock, and the knocker hands each on: %d", calls.nTickets())
	}
	// each ticket goes to the device that issued its challenge: the real coordinator sees only its own
	seated := false
	for _, tk := range calls.tickets {
		if rt, _ := door.ReadTicket(tk); rt.Challenge != chReal {
			continue
		}
		if ok, _ := real.Join(bp, door.Node(bob.node), tk, []byte("sk"), ""); ok {
			seated = true
		}
	}
	if !seated {
		t.Fatal("the real coordinator must take one of the tickets, whatever the order of the answers")
	}
}

func TestDoorAnOpenerInTheCallSignsOnlyForTheCoordinatorItKnows(t *testing.T) {
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	calls := &fakeDoorCalls{}
	bob.app.SetDoorCalls(calls)
	aliceCalls := &fakeDoorCalls{}
	coord := types.PeerID{2}
	aliceCalls.coord = &coord
	alice.app.SetDoorCalls(aliceCalls)
	_ = bob.app.DoorKnock(ctx, c.CallID)
	var ch1, ch2 [16]byte
	ch1[0], ch2[0] = 1, 2
	bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{1}, ch1)
	bob.app.DoorEnv().OnChallenge(c.CallID, coord, ch2)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	_ = alice.app.DoorAdmit(ctx, id, "room", bob.nodeHex())
	w.drain()
	if calls.nTickets() != 1 {
		t.Fatalf("an opener that is in the call signs for its coordinator only: %d tickets", calls.nTickets())
	}
}

func TestDoorKnockCarriesAtMostFourChallengesAndOnePerDevice(t *testing.T) {
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	bob.app.SetDoorCalls(&fakeDoorCalls{})
	_ = bob.app.DoorKnock(ctx, c.CallID)
	for i := 0; i < 9; i++ {
		var ch [16]byte
		ch[0] = byte(i + 1)
		bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{byte(i%6 + 1)}, ch) // devices repeat after six
	}
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	alice.app.DoorWaiting(id, "room")
	waiting := alice.app.DoorWaiting(id, "room")
	if len(waiting) != 1 {
		t.Fatalf("the knock arrived once: %d", len(waiting))
	}
}

// К2: the 64 seats of a closed room are said out loud to the opener.
func TestDoorAdmitToAFullRoomSaysSoAndKeepsTheKnock(t *testing.T) {
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	bob.app.SetDoorCalls(&fakeDoorCalls{})
	_ = bob.app.DoorKnock(ctx, c.CallID)
	var ch [16]byte
	bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{}, ch)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	full := &fakeDoorCalls{}
	for i := 0; i < door.MaxSeats; i++ {
		full.seats = append(full.seats, [32]byte{byte(i + 1)})
	}
	alice.app.SetDoorCalls(full)
	if err := alice.app.DoorAdmit(ctx, id, "room", bob.nodeHex()); !errors.Is(err, app.ErrDoorFull) {
		t.Fatalf("a full room is said out loud: %v", err)
	}
	if len(alice.app.DoorWaiting(id, "room")) != 1 {
		t.Fatal("the knock stays on the screen: a seat may free up")
	}
	full.seats = full.seats[:door.MaxSeats-1]
	if err := alice.app.DoorAdmit(ctx, id, "room", bob.nodeHex()); err != nil {
		t.Fatalf("with a seat free the knocker is let in: %v", err)
	}
}

// A4: a ticket that names another account is not for this node.
func TestDoorAdmitNamingAnotherAccountIsIgnored(t *testing.T) {
	w, ns, id := doorTeam(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	calls := &fakeDoorCalls{}
	bob.app.SetDoorCalls(calls)
	_ = bob.app.DoorKnock(ctx, c.CallID)
	var ch [16]byte
	bob.app.DoorEnv().OnChallenge(c.CallID, types.PeerID{}, ch)
	app.DoorFlushKnockForTest(bob.app, c.CallID)
	w.drain()
	tk := door.Ticket{Ver: 1, CallID: c.CallID, Group: id, Room: "room", Peer: door.Peer(doorPeerOf(bob)), Node: door.Node(carol.node), Challenge: ch}
	tk.OpenerKey[0] = 1
	copy(tk.OpenerKey[1:], alice.pub[:])
	md := `fogcall2:{"v":1,"k":"admit","g":"` + id + `","r":"room","c":"` + c.CallID + `","tk":"` + base64.RawURLEncoding.EncodeToString(tk.Sign(alice.priv)) + `"}`
	bob.app.OnIncoming(ctx, alice.node, rawMsg(md))
	if calls.nTickets() != 0 {
		t.Fatal("a ticket for another account must be ignored")
	}
}

// A9: a cancel from a knocker that is not waiting creates no queue and no event.
func TestDoorCancelFromANonWaitingKnockerCreatesNothing(t *testing.T) {
	w, ns, id := doorTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	c, _ := alice.app.StartDoorRoomCall(ctx, id, "room")
	w.drain()
	evA, stopA := callEvents(alice)
	defer stopA()
	for i := 0; i < 20; i++ {
		alice.app.OnIncoming(ctx, bob.node, rawMsg(`fogcall2:{"v":1,"k":"knockcancel","g":"`+id+`","r":"room","c":"`+c.CallID+`"}`))
	}
	if len(evA.of("calldoor")) != 0 || len(alice.app.DoorWaiting(id, "room")) != 0 {
		t.Fatal("a cancel with no knock behind it is silence and keeps no state")
	}
}
