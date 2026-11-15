package call

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/door"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/internal/testutil"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

// The door in the call layer: the coordinator takes a join only with a ticket for its own challenge.

type account struct {
	priv ed25519.PrivateKey
	akey [33]byte
	node [32]byte
}

func newAccount() account {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	var a account
	a.priv = priv
	a.akey[0] = 1
	copy(a.akey[1:], pub)
	a.node = sha256.Sum256(a.akey[:])
	return a
}

type fakeLog struct {
	mu      sync.Mutex
	has     bool
	members map[[32]byte]bool
	mods    map[[32]byte]bool
}

func (l *fakeLog) HasLog() bool { return l.has }
func (l *fakeLog) Member(n [32]byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.members[n]
}
func (l *fakeLog) Moderator(n [32]byte) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.mods[n]
}

type doorHarness struct {
	callID, group, room string
	starter             account
	log                 *fakeLog
	node                map[types.PeerID][32]byte
	mu                  sync.Mutex
	challenges          chan [16]byte
}

func (h *doorHarness) Door(id string) (door.Config, bool) {
	if id != h.callID {
		return door.Config{}, false
	}
	return door.Config{CallID: h.callID, Group: h.group, Room: h.room, Starter: h.starter.node, Log: h.log}, true
}
func (h *doorHarness) NodeOf(p types.PeerID) ([32]byte, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	n, ok := h.node[p]
	return n, ok
}
func (h *doorHarness) OnChallenge(_ string, _ types.PeerID, ch [16]byte) { h.challenges <- ch }

func newDoorHarness(t *testing.T) *doorHarness {
	t.Helper()
	h := &doorHarness{group: "g1", room: "voice", starter: newAccount(), node: map[types.PeerID][32]byte{}, challenges: make(chan [16]byte, 4)}
	h.log = &fakeLog{has: true, members: map[[32]byte]bool{h.starter.node: true}, mods: map[[32]byte]bool{}}
	var salt [16]byte
	_, _ = rand.Read(salt[:])
	h.callID = door.CallID(h.starter.node, h.group, h.room, salt)
	return h
}

func (h *doorHarness) person(id types.PeerID, member bool) account {
	a := newAccount()
	h.mu.Lock()
	h.node[id] = a.node
	h.mu.Unlock()
	if member {
		h.log.mu.Lock()
		h.log.members[a.node] = true
		h.log.mu.Unlock()
	}
	return a
}

func doorRoom(t *testing.T, h *doorHarness, n int) (*mesh, []*testNode) {
	t.Helper()
	m := newMesh()
	nodes := make([]*testNode, n)
	for i := range nodes {
		s := newTestSigner()
		cm := newCallManager(meshPort{m, s.id()}, s, s.id())
		nodes[i] = &testNode{cm: cm, id: s.id(), log: &mediaLog{}}
		m.mu.Lock()
		m.nodes[s.id()] = cm
		m.mu.Unlock()
		cm.SetDoorEnv(h)
	}
	h.mu.Lock()
	h.node[nodes[0].id] = h.starter.node
	h.mu.Unlock()
	t.Cleanup(func() {
		for _, nd := range nodes {
			_ = nd.cm.LeaveRoom()
		}
	})
	return m, nodes
}

func joinAsStarter(t *testing.T, h *doorHarness, nd *testNode) {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key) // a door call's room key is random: nothing in a link derives it
	require.NoError(t, nd.cm.JoinRoom(h.callID, nd.id, key, tree.PeerNodeProfile{UploadKbps: 40000, MaxRelayChildren: 2}))
}

func knockAt(t *testing.T, h *doorHarness, nd *testNode, coord types.PeerID) {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key) // the knocker has no key: the coordinator issues the current one at the seat
	require.NoError(t, nd.cm.JoinRoom(h.callID, coord, key, tree.PeerNodeProfile{UploadKbps: 4000}))
}

func (h *doorHarness) ticket(opener account, peer types.PeerID, node [32]byte, ch [16]byte) []byte {
	return door.Ticket{Ver: 1, CallID: h.callID, Group: h.group, Room: h.room, Peer: door.Peer(peer), Node: node,
		OpenerKey: opener.akey, Challenge: ch}.Sign(opener.priv)
}

func memberCount(nd *testNode) int {
	s, ok := nd.cm.Snapshot()
	if !ok {
		return 0
	}
	return len(s.Members)
}

func TestDoorKnockerIsLetInByTheStartersTicket(t *testing.T) {
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	kacc := h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)

	// a call with a door takes no join before the ticket: the coordinator still has one member
	time.Sleep(300 * time.Millisecond)
	require.Equal(t, 1, memberCount(starter), "no join was sent without a ticket")

	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	var ch [16]byte
	select {
	case ch = <-h.challenges:
	case <-time.After(testutil.Slow(3 * time.Second)):
		t.Fatal("the coordinator did not answer the ask with a challenge")
	}
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch)))
	require.Eventually(t, func() bool { return memberCount(starter) == 2 && starter.cm.DoorSeated(h.callID, knocker.id) },
		testutil.Slow(5*time.Second), 20*time.Millisecond, "the knocker must be let in and seated")
}

func TestDoorJoinWithoutATicketIsSilence(t *testing.T) { // B9
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	// a modified client sends a join with a junk ticket
	knocker.cm.mu.Lock()
	room := knocker.cm.activeRoom
	knocker.cm.doorRoomLocked(room)
	knocker.cm.doors.ticket = []byte("junk")
	knocker.cm.sendJoinLocked(room, knocker.cm.now())
	knocker.cm.mu.Unlock()
	time.Sleep(testutil.Slow(500 * time.Millisecond))
	require.Equal(t, 1, memberCount(starter), "a junk ticket seats nobody")
	require.False(t, starter.cm.DoorSeated(h.callID, knocker.id))
}

func TestDoorAskFromANonMemberGetsNoChallenge(t *testing.T) { // B25
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, outsider := nodes[0], nodes[1]
	h.person(outsider.id, false)
	joinAsStarter(t, h, starter)
	knockAt(t, h, outsider, starter.id)
	require.NoError(t, outsider.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	select {
	case <-h.challenges:
		t.Fatal("a non-member must get no challenge")
	case <-time.After(testutil.Slow(500 * time.Millisecond)):
	}
}

func TestDoorWithoutAnEnvironmentTheDoorIsShut(t *testing.T) { // fail closed
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	starter.cm.SetDoorEnv(nil)
	kacc := h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	// the knocker cannot even get a challenge; a forged ticket for a challenge of its own invention fails too
	var ch [16]byte
	_, _ = rand.Read(ch[:])
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch)))
	time.Sleep(testutil.Slow(500 * time.Millisecond))
	require.Equal(t, 1, memberCount(starter))
}

func TestDoorLeaveRemovesTheSeatInTheCallLayer(t *testing.T) { // A4
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	kacc := h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	ch := <-h.challenges
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch)))
	require.Eventually(t, func() bool { return starter.cm.DoorSeated(h.callID, knocker.id) }, testutil.Slow(5*time.Second), 20*time.Millisecond)
	require.NoError(t, knocker.cm.LeaveRoom())
	require.Eventually(t, func() bool { return !starter.cm.DoorSeated(h.callID, knocker.id) && memberCount(starter) == 1 },
		testutil.Slow(5*time.Second), 20*time.Millisecond, "leaving takes the seat at once")
}

func TestDoorNodeLeftGroupKicksTheSeat(t *testing.T) { // B28
	h := newDoorHarness(t)
	_, nodes := doorRoom(t, h, 2)
	starter, knocker := nodes[0], nodes[1]
	kacc := h.person(knocker.id, true)
	joinAsStarter(t, h, starter)
	knockAt(t, h, knocker, starter.id)
	require.NoError(t, knocker.cm.DoorAsk(h.callID, []types.PeerID{starter.id}))
	ch := <-h.challenges
	require.NoError(t, knocker.cm.SetDoorTicket(h.callID, h.ticket(h.starter, knocker.id, kacc.node, ch)))
	require.Eventually(t, func() bool { return starter.cm.DoorSeated(h.callID, knocker.id) }, testutil.Slow(5*time.Second), 20*time.Millisecond)
	starter.cm.DoorNodeLeftGroup(h.callID, kacc.node)
	require.Eventually(t, func() bool { return !starter.cm.DoorSeated(h.callID, knocker.id) && memberCount(starter) == 1 },
		testutil.Slow(5*time.Second), 20*time.Millisecond)
}
