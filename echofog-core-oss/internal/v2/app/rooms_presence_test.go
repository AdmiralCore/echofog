package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
	"google.golang.org/protobuf/proto"
)

// ---- voice rooms: entering by presence, repeated announcements, two rooms of one channel -----------------------

// roomPost puts the announcements of rooms into the queues of the members, as the space log of a running node
// would let it.
type roomPost struct {
	*convsync.Engine
	port *gPort
}

func (p roomPost) SendRoom(_ convlog.Conv, to [32]byte, m *chatpb.PersonalMessageProto, _ func()) bool {
	w := p.port.w
	w.mu.Lock()
	defer w.mu.Unlock()
	l := gLetter{from: p.port.self, to: to, pm: proto.Clone(m).(*chatpb.PersonalMessageProto), letter: true}
	w.queue = append(w.queue, l)
	w.sentLog = append(w.sentLog, l)
	return true
}

func roomTeam(t *testing.T, n int) (*gWorld, []*gNode, string) {
	t.Helper()
	groupWorldConfig = func(c *app.Config) { c.Convs = roomPost{c.Convs.(*convsync.Engine), c.Chat.(*gPort)} }
	defer func() { groupWorldConfig = nil }()
	w, ns, id := team(t, n)
	if _, err := ns[0].app.GroupChannelSave(context.Background(), id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	return w, ns, id
}

// pump delivers what is sent while the test does something that waits for an answer.
func (w *gWorld) pump() (stop func()) {
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		for {
			select {
			case <-done:
				return
			default:
			}
			w.mu.Lock()
			if len(w.queue) == 0 {
				w.mu.Unlock()
				time.Sleep(5 * time.Millisecond)
				continue
			}
			l := w.queue[0]
			w.queue = w.queue[1:]
			dst, drop := w.nodes[l.to], w.drop
			w.mu.Unlock()
			if dst == nil || drop != nil && drop(l) {
				continue
			}
			if l.letter {
				_ = dst.app.SpaceLetters().TakeMember(context.Background(), w.pubs[l.from], l.pm)
			} else {
				dst.app.OnIncoming(context.Background(), l.from, l.pm)
			}
		}
	}()
	return func() { close(done); <-finished }
}

// cut loses everything on the way until mend.
func (w *gWorld) cut() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.drop = func(gLetter) bool { return true }
}

func (w *gWorld) mend() {
	w.drain()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.drop = nil
}

func (w *gWorld) later(d time.Duration) { w.clk.off.Add(int64(d)) }

func enterRoom(t *testing.T, n *gNode, id string) app.GroupCallInfo {
	t.Helper()
	c, err := n.app.StartRoomCall(context.Background(), id, "room")
	if err != nil {
		t.Fatalf("StartRoomCall: %v", err)
	}
	return c
}

func roomOf(t *testing.T, n *gNode, id string) app.GroupCallInfo {
	t.Helper()
	c, ok := n.app.ActiveGroupCall(id, "room")
	if !ok {
		t.Fatal("no room")
	}
	return c
}

func stay(t *testing.T, id string, rooms map[*gNode]app.GroupCallInfo) {
	t.Helper()
	for n := range rooms {
		c := roomOf(t, n, id)
		if err := n.app.KeepGroupCallAlive(context.Background(), id, "room", c.CallID, c.Coordinator); err != nil {
			t.Fatal(err)
		}
	}
}

func TestThreeWhoEnterAtOnceEndInOneRoom(t *testing.T) {
	for rep := 0; rep < 5; rep++ {
		w, ns, id := roomTeam(t, 3)
		stop := w.pump()
		var wg sync.WaitGroup
		for i, n := range ns {
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(time.Duration(i*(rep%2)) * 400 * time.Millisecond)
				if _, err := n.app.StartRoomCall(context.Background(), id, "room"); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		stop()
		w.drain()
		for _, n := range ns {
			n.app.RoomBeaconsForTest()
		}
		w.drain()
		want := roomOf(t, ns[0], id).CallID
		for i, n := range ns[1:] {
			if got := roomOf(t, n, id).CallID; got != want {
				t.Fatalf("run %d: member %d is in another room", rep, i+1)
			}
		}
	}
}

func TestEnteringARoomWhoseStartWasMissedFindsIt(t *testing.T) {
	w, ns, id := roomTeam(t, 2)
	alice, bob := ns[0], ns[1]
	c := enterRoom(t, alice, id)
	w.drain()
	bob.app.ForgetGroupCalls()
	stop := w.pump()
	defer stop()
	if got := enterRoom(t, bob, id); got.CallID != c.CallID {
		t.Fatalf("a room of its own instead of the live one: %+v", got)
	}
}

func TestTheYoungerRoomMovesToTheOlderOnce(t *testing.T) {
	w, ns, id := roomTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ev, unsub := callEvents(bob)
	defer unsub()
	w.cut()
	a := enterRoom(t, alice, id)
	w.later(25 * time.Second)
	b := enterRoom(t, bob, id)
	w.later(5 * time.Second)
	w.mend()
	alice.app.RoomBeaconsForTest()
	w.drain()
	if got := roomOf(t, bob, id); got.CallID != a.CallID {
		t.Fatalf("the younger room did not move")
	}
	moves := ev.of("callmove")
	if len(moves) != 1 || moves[0].CallID != a.CallID || moves[0].Coordinator != a.Coordinator || moves[0].Room != "room" {
		t.Fatalf("events %+v", ev.got)
	}
	// what is still said of the room that was left does not call back
	sendRoomAlive(t, w, alice, bob, id, b.CallID, 2000, "MMMMMMMMMMM")
	w.drain()
	for i := 0; i < 5; i++ {
		w.later(20 * time.Second)
		stay(t, id, map[*gNode]app.GroupCallInfo{alice: a, bob: a})
		alice.app.RoomBeaconsForTest()
		bob.app.RoomBeaconsForTest()
		w.drain()
	}
	if roomOf(t, alice, id).CallID != a.CallID || roomOf(t, bob, id).CallID != a.CallID || len(ev.of("callmove")) != 1 {
		t.Fatalf("the rooms went back and forth: %+v", ev.of("callmove"))
	}
}

func hashLess(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return slices.Compare(x[:], y[:]) < 0
}

func TestRoomsMadeAtOnceGoToTheSmallerHash(t *testing.T) {
	w, ns, id := roomTeam(t, 2)
	alice, bob := ns[0], ns[1]
	w.cut()
	a := enterRoom(t, alice, id)
	b := enterRoom(t, bob, id)
	w.mend()
	alice.app.RoomBeaconsForTest()
	bob.app.RoomBeaconsForTest()
	w.drain()
	want := a.CallID
	if hashLess(b.CallID, a.CallID) {
		want = b.CallID
	}
	if x, y := roomOf(t, alice, id).CallID, roomOf(t, bob, id).CallID; x != want || y != want {
		t.Fatalf("alice in %s, bob in %s, want %s", x, y, want)
	}
}

func TestTwoOldRoomsStayAndAreToldOf(t *testing.T) {
	w, ns, id := roomTeam(t, 2)
	alice, bob := ns[0], ns[1]
	ev, unsub := callEvents(bob)
	defer unsub()
	w.cut()
	a := enterRoom(t, alice, id)
	b := enterRoom(t, bob, id)
	both := map[*gNode]app.GroupCallInfo{alice: a, bob: b}
	w.later(60 * time.Second)
	stay(t, id, both)
	w.later(70 * time.Second)
	stay(t, id, both)
	w.mend()
	for i := 0; i < 2; i++ {
		alice.app.RoomBeaconsForTest()
		bob.app.RoomBeaconsForTest()
		w.drain()
		w.later(20 * time.Second)
	}
	if roomOf(t, alice, id).CallID != a.CallID || roomOf(t, bob, id).CallID != b.CallID || len(ev.of("callmove")) != 0 {
		t.Fatal("an old room moved by itself")
	}
	if other := ev.of("callother"); len(other) != 1 || other[0].CallID != a.CallID || other[0].Count != 1 || other[0].Room != "room" {
		t.Fatalf("events %+v", ev.got)
	}
}

// sendRoomAlive puts a letter of from into the queue of to that tells of a live room.
func sendRoomAlive(t *testing.T, w *gWorld, from, to *gNode, id, callID string, age int, nonce string) {
	t.Helper()
	peer := types.PeerPubKeyToID(types.PeerPublicKey(from.pub))
	md := fmt.Sprintf(`fogcall2:{"v":1,"k":"alive","g":%q,"r":"room","c":%q,"o":%q,"d":%q,"f":%q,"ag":%d,"lv":true,"nm":1,"nc":%q}`,
		id, callID, peer.String(), peer.String(), hex.EncodeToString(from.node[:]), age, nonce)
	w.mu.Lock()
	defer w.mu.Unlock()
	w.queue = append(w.queue, gLetter{from: from.node, to: to.node, pm: &chatpb.PersonalMessageProto{Metadata: md}, letter: true})
}

func TestAnAgeThatGrewTooFastIsNotBelieved(t *testing.T) {
	w, ns, id := roomTeam(t, 2)
	alice, bob := ns[0], ns[1]
	w.cut()
	b := enterRoom(t, bob, id)
	w.later(50 * time.Second)
	w.mend()
	sendRoomAlive(t, w, alice, bob, id, "call_young", 0, "AAAAAAAAAAA")
	w.drain()
	w.later(5 * time.Second)
	sendRoomAlive(t, w, alice, bob, id, "call_young", 100, "EEEEEEEEEEE")
	w.drain()
	if roomOf(t, bob, id).CallID != b.CallID {
		t.Fatal("a room that aged a hundred seconds in five took the place of another")
	}
	// the first word of a room is believed: a member of the space is trusted that far
	sendRoomAlive(t, w, alice, bob, id, "call_older", 100, "IIIIIIIIIII")
	w.drain()
	if roomOf(t, bob, id).CallID != "call_older" {
		t.Fatal("an older room was not moved to")
	}
}

func TestAnAnnouncementOverASessionMergesNothing(t *testing.T) {
	w, ns, id := roomTeam(t, 2)
	alice, bob := ns[0], ns[1]
	w.cut()
	enterRoom(t, alice, id)
	w.later(25 * time.Second)
	b := enterRoom(t, bob, id)
	w.mend()
	alice.app.RoomBeaconsForTest()
	w.mu.Lock()
	for i := range w.queue {
		w.queue[i].letter = false
	}
	w.mu.Unlock()
	w.drain()
	if roomOf(t, bob, id).CallID != b.CallID {
		t.Fatal("a message of a session moved a room")
	}
}

func TestARepeatedRoomAnnouncementIsDropped(t *testing.T) {
	w, ns, id := roomTeam(t, 2)
	alice, bob := ns[0], ns[1]
	c := enterRoom(t, alice, id)
	w.drain()
	w.mu.Lock()
	w.sentLog = nil
	w.mu.Unlock()
	if err := bob.app.KeepGroupCallAlive(context.Background(), id, "room", c.CallID, c.Coordinator); err != nil {
		t.Fatal(err)
	}
	w.mu.Lock()
	var said []gLetter
	for _, l := range w.sentLog {
		if l.to == alice.node && strings.Contains(l.pm.GetMetadata(), `"k":"alive"`) {
			said = append(said, l)
		}
	}
	w.mu.Unlock()
	w.drain()
	if len(said) != 1 || !said[0].letter || len(roomOf(t, alice, id).Members) != 2 {
		t.Fatalf("said %+v, the room %+v", said, roomOf(t, alice, id))
	}
	if err := bob.app.LeaveRoomCall(context.Background(), id, "room", c.CallID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	w.mu.Lock()
	w.queue = append(w.queue, said[0])
	w.mu.Unlock()
	w.drain()
	if m := roomOf(t, alice, id).Members; len(m) != 1 {
		t.Fatalf("the repeat put the member back: %v", m)
	}
}

func TestAnAnnouncementKeptLongerThanAMinuteLeadsNowhere(t *testing.T) {
	for _, tc := range []struct {
		kept  time.Duration
		leads bool
	}{{2 * time.Minute, false}, {30 * time.Second, true}} {
		w, ns, id := roomTeam(t, 2)
		restore := app.SetRoomStoredForTest(func(context.Context) (time.Time, bool) { return w.clk.Now().Add(-tc.kept), true })
		enterRoom(t, ns[0], id)
		w.drain()
		restore()
		if _, ok := ns[1].app.ActiveGroupCall(id, "room"); ok != tc.leads {
			t.Errorf("kept %v: a room %v", tc.kept, ok)
		}
	}
}

func TestARoomAnswersWhoEntersAtMostOnceInTwoSeconds(t *testing.T) {
	w, ns, id := roomTeam(t, 2)
	alice, bob := ns[0], ns[1]
	enterRoom(t, alice, id)
	w.drain()
	ask := func() int {
		w.mu.Lock()
		w.sentLog = nil
		w.queue = append(w.queue, gLetter{from: bob.node, to: alice.node, letter: true,
			pm: &chatpb.PersonalMessageProto{Metadata: fmt.Sprintf(`fogcall2:{"v":1,"k":"enter","g":%q,"r":"room"}`, id)}})
		w.mu.Unlock()
		w.drain()
		w.mu.Lock()
		defer w.mu.Unlock()
		n := 0
		for _, l := range w.sentLog {
			if l.from == alice.node && strings.Contains(l.pm.GetMetadata(), `"k":"alive"`) && strings.Contains(l.pm.GetMetadata(), `"lv":true`) {
				n++
			}
		}
		return n
	}
	if first, second := ask(), ask(); first != 1 || second != 0 {
		t.Fatalf("answers %d and %d", first, second)
	}
	w.later(2 * time.Second)
	if third := ask(); third != 1 {
		t.Fatalf("after two seconds: %d answers", third)
	}
}
