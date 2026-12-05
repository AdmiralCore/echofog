package app_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// Two rooms of one channel made at once. Where a member cannot be written to by letter, the announcement goes
// over chat/2, and a room that has just begun heeds it too.

// noQueues is a space whose queues take no announcement: all of them go over the sessions.
type noQueues struct{ roomPost }

func (noQueues) SendRoom(convlog.Conv, [32]byte, *chatpb.PersonalMessageProto, func()) bool {
	return false
}

func sessionTeam(t *testing.T, n int) (*gWorld, []*gNode, string) {
	t.Helper()
	groupWorldConfig = func(c *app.Config) { c.Convs = noQueues{roomPost{c.Convs.(*convsync.Engine), c.Chat.(*gPort)}} }
	defer func() { groupWorldConfig = nil }()
	w, ns, id := team(t, n)
	if _, err := ns[0].app.GroupChannelSave(context.Background(), id, convlog.ChannelSpec{ID: "room", Name: "Комната", Voice: true}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	return w, ns, id
}

func TestTwoRoomsMadeAtOnceOverSessionsBecomeOne(t *testing.T) {
	both := 0
	for rep := 0; rep < 20; rep++ {
		w, ns, id := sessionTeam(t, 2)
		alice, bob := ns[0], ns[1]
		stop := w.pump()
		var wg sync.WaitGroup
		made := make([]app.GroupCallInfo, 2)
		for i, n := range []*gNode{alice, bob} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				time.Sleep(time.Duration(i*rep*5) * time.Millisecond)
				c, err := n.app.StartRoomCall(context.Background(), id, "room")
				if err != nil {
					t.Error(err)
				}
				made[i] = c
			}()
		}
		wg.Wait()
		stop()
		w.drain()
		x, y := roomOf(t, alice, id).CallID, roomOf(t, bob, id).CallID
		if x != y {
			t.Fatalf("run %d: two rooms", rep)
		}
		if a, b := made[0].CallID, made[1].CallID; a != b {
			both++
			want := a
			if hashLess(b, a) {
				want = b
			}
			if x != want {
				t.Fatalf("run %d: the room with the greater hash stayed", rep)
			}
		}
		for i := 0; i < 3; i++ {
			w.later(20 * time.Second)
			stay(t, id, map[*gNode]app.GroupCallInfo{alice: {}, bob: {}})
			alice.app.RoomBeaconsForTest()
			bob.app.RoomBeaconsForTest()
			w.drain()
		}
		if a, b := roomOf(t, alice, id).CallID, roomOf(t, bob, id).CallID; a != x || b != x {
			t.Fatalf("run %d: the rooms went back and forth", rep)
		}
	}
	if both == 0 {
		t.Fatal("no run made two rooms: the test tries nothing")
	}
}

// asSessions makes what waits to be delivered arrive over chat/2 and not as letters of members.
func asSessions(w *gWorld) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.queue {
		w.queue[i].letter = false
	}
}

func TestAYoungRoomMovesToAnOlderOneToldOfOverASession(t *testing.T) {
	w, ns, id := sessionTeam(t, 2)
	alice, bob := ns[0], ns[1]
	w.cut()
	enterRoom(t, bob, id)
	w.mend()
	sendRoomAlive(t, w, alice, bob, id, "call_older", 25, "QQQQQQQQQQQ")
	asSessions(w)
	w.drain()
	if roomOf(t, bob, id).CallID != "call_older" {
		t.Fatal("the room of a few seconds did not move")
	}
}
