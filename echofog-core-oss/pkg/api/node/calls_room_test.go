package node

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/internal/v2/app"
	v2node "github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/require"
)

// v2Net routes dials of one process to the queue of the stack that owns the device: a voice room
// of three desktops needs a third stack, and the dialer of the pair harness knows only two.
type v2Net struct {
	mu sync.Mutex
	q  map[v2node.DeviceID]*v2Queue
}

func newV2Net() *v2Net { return &v2Net{q: map[v2node.DeviceID]*v2Queue{}} }

func (n *v2Net) register(d v2node.DeviceID, q *v2Queue) {
	n.mu.Lock()
	n.q[d] = q
	n.mu.Unlock()
}

func (n *v2Net) queueOf(d v2node.DeviceID) *v2Queue {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.q[d]
}

// v2Room is three desktops of one process, each on its own profile and runtime.
type v2Room struct {
	peers []*v2Peer
	net   *v2Net
}

func newV2Room(t *testing.T) *v2Room {
	t.Helper()
	r := &v2Room{net: newV2Net()}
	r.peers = []*v2Peer{newV2Peer(t, "room-a"), newV2Peer(t, "room-b"), newV2Peer(t, "room-c")}
	for _, p := range r.peers {
		p.net, p.all = r.net, r.peers
	}
	for _, p := range r.peers {
		p.start()
		p.api.v2l.Lock()
		s := p.api.v2s
		p.api.v2l.Unlock()
		r.net.register(s.rt.Status().Device, p.queue())
	}
	return r
}

func (p *v2Peer) device(t *testing.T) v2node.DeviceID {
	t.Helper()
	p.api.v2l.Lock()
	defer p.api.v2l.Unlock()
	return p.api.v2s.rt.Status().Device
}

// connect opens the session one stack needs to carry a voice frame to another.
func connect(t *testing.T, from, to *v2Peer) {
	t.Helper()
	from.api.v2l.Lock()
	rt := from.api.v2s.rt
	from.api.v2l.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, _, err := rt.Session(ctx, to.device(t), v2node.DialOpt{Explicit: true})
	require.NoError(t, err, "a session between two voice room members")
}

// roomCall is the call of a voice room as the channel list shows it (the live data of the row).
func roomCall(t *testing.T, p *v2Peer, group, room string) (GroupCall, bool) {
	t.Helper()
	chs, err := p.api.ChatChannels(ChatRef{Kind: "group", ID: group})
	require.NoError(t, err)
	for _, ch := range chs {
		if ch.ID == room {
			if ch.Call == nil {
				return GroupCall{}, false
			}
			return *ch.Call, true
		}
	}
	return GroupCall{}, false
}

// cCalls is the app layer of the stack (the calls of groups and of their rooms).
func cCalls(t *testing.T, p *v2Peer) *app.App {
	t.Helper()
	p.api.v2l.Lock()
	defer p.api.v2l.Unlock()
	return p.api.v2s.ap
}

// peerIDOf is the calls' name of a stack (the v1 peer ID the call transport routes media by).
func peerIDOf(t *testing.T, p *v2Peer) types.PeerID {
	t.Helper()
	p.api.v2l.Lock()
	defer p.api.v2l.Unlock()
	return p.api.v2s.calls.Self()
}

func roomRoster(t *testing.T, p *v2Peer) []string {
	t.Helper()
	return p.api.GetCallRoster().Members
}

func hassPeer(list []string, peer string) bool {
	for _, m := range list {
		if m == peer {
			return true
		}
	}
	return false
}

// Three desktops in one process join a voice room of one space: a click joins each, everybody hears
// everybody, one leaves and the two stay, one comes back after the drop, and the last one closes the
// room for all. No Docker; the carriers are in memory (CALLS-DESKTOP-1 step 1, part 2).
func TestV2VoiceRoomOfThree(t *testing.T) {
	r := newV2Room(t)
	a, b, c := r.peers[0], r.peers[1], r.peers[2]
	// the standing contact links of every pair, as the desktop makes them (the group mesh and the
	// join request of a newcomer travel over the chat sessions these give)
	for i := 0; i < len(r.peers); i++ {
		for j := i + 1; j < len(r.peers); j++ {
			befriend(t, r.peers[i], r.peers[j])
		}
	}

	// a space of the three, and a voice room in it
	g, err := a.api.CreateGroup("Команда", "рабочий чат", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "the second is in the space", func() bool {
		for _, p := range []*v2Peer{a, b} {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 2 {
				return false
			}
		}
		return true
	})
	inv, err = a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = c.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "the three are in the space", func() bool {
		for _, p := range r.peers {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 3 {
				return false
			}
		}
		return true
	})
	ch, err := a.api.ChatChannelSave(ChatRef{Kind: "group", ID: g.ID}, ChannelSpec{ID: "room", Name: "Голосовая", Voice: true})
	require.NoError(t, err)
	eventually(t, "the room is in the channel list of every desktop", func() bool {
		for _, p := range r.peers {
			chs, err := p.api.ChatChannels(ChatRef{Kind: "group", ID: g.ID})
			if err != nil {
				return false
			}
			found := false
			for _, x := range chs {
				if x.ID == ch.ID {
					found = true
				}
			}
			if !found {
				return false
			}
		}
		return true
	})

	// one click on the room: the first starts it, the others join the same call from the live row
	started, err := a.api.StartRoomCall(g.ID, ch.ID)
	require.NoError(t, err)
	require.NotEmpty(t, started.CallID)
	eventually(t, "the room's call is in the live channel list of the others", func() bool {
		for _, p := range []*v2Peer{b, c} {
			call, ok := roomCall(t, p, g.ID, ch.ID)
			if !ok || call.CallID != started.CallID || call.Coordinator != started.Coordinator {
				return false
			}
		}
		return true
	})
	for _, p := range []*v2Peer{b, c} {
		call, err := p.api.StartRoomCall(g.ID, ch.ID)
		require.NoError(t, err)
		require.Equal(t, started.CallID, call.CallID, "a click joins the call that is going on")
		_, err = p.api.JoinCall(call.CallID, call.Coordinator)
		require.NoError(t, err)
	}
	_, err = a.api.JoinCall(started.CallID, started.Coordinator)
	require.NoError(t, err)
	// the UI announces the member as present right after joining, as v1 did
	for _, p := range r.peers {
		require.NoError(t, p.api.KeepRoomCallAlive(g.ID, ch.ID, started.CallID, started.Coordinator))
	}

	// the live roster of the media call gathers all three
	ids := map[*v2Peer]string{}
	accounts := map[*v2Peer]string{}
	for _, p := range r.peers {
		ids[p] = peerIDOf(t, p).String() // the call layer's peer (a device on v2)
		accounts[p] = p.wantNode()       // the account node the announcements name
	}
	eventually(t, "every desktop sees all three in the call roster", func() bool {
		for p, self := range ids {
			got := roomRoster(t, p)
			for _, other := range ids {
				if other != self && !hassPeer(got, other) {
					return false
				}
			}
		}
		return true
	})

	// voice goes both ways between every pair: a frame from each reaches each of the other two
	for _, p := range r.peers {
		for _, q := range r.peers {
			if p != q {
				connect(t, p, q)
			}
		}
	}
	heard := map[*v2Peer]chan []byte{}
	for _, p := range r.peers {
		ch := make(chan []byte, 8)
		heard[p] = ch
		p.api.v2l.Lock()
		p.api.v2s.rt.CallTransport().RegisterFastFrameHandler(transport.MediaAudio, func(frame []byte, _ types.PeerID) error {
			select {
			case ch <- append([]byte(nil), frame...):
			default:
			}
			return nil
		})
		p.api.v2l.Unlock()
	}
	for i, from := range r.peers {
		for _, to := range r.peers {
			if to == from {
				continue
			}
			from.api.v2l.Lock()
			tr := from.api.v2s.rt.CallTransport()
			from.api.v2l.Unlock()
			require.NoError(t, tr.SendUnreliableFrame(peerIDOf(t, to), transport.MediaAudio, []byte(fmt.Sprintf("voice-%d", i))))
		}
	}
	for i, p := range r.peers {
		const want = 2 // from each of the other two
		got := 0
		deadline := time.After(10 * time.Second)
		for got < want {
			select {
			case <-heard[p]:
				got++
			case <-deadline:
				t.Fatalf("desktop %d heard %d of %d voice frames", i, got, want)
			}
		}
	}

	// one leaves: the others stay in the room and in the call
	left := c
	require.NoError(t, left.api.LeaveRoomCall(g.ID, ch.ID, started.CallID))
	require.NoError(t, left.api.LeaveCall())
	eventually(t, "the two who stay keep the room", func() bool {
		for _, p := range []*v2Peer{a, b} {
			call, has := roomCall(t, p, g.ID, ch.ID)
			if !has || call.CallID != started.CallID || !hassPeer(call.Members, accounts[a]) || !hassPeer(call.Members, accounts[b]) {
				return false
			}
			if hassPeer(roomRoster(t, p), ids[c]) {
				return false
			}
		}
		return true
	})

	// the drop is over: one click brings the third back into the same room call
	back, err := left.api.StartRoomCall(g.ID, ch.ID)
	require.NoError(t, err)
	require.Equal(t, started.CallID, back.CallID)
	_, err = left.api.JoinCall(back.CallID, back.Coordinator)
	require.NoError(t, err)
	require.NoError(t, left.api.KeepRoomCallAlive(g.ID, ch.ID, back.CallID, back.Coordinator))
	eventually(t, "the third is back in the roster of all three", func() bool {
		for p, self := range ids {
			got := roomRoster(t, p)
			for _, other := range ids {
				if other != self && !hassPeer(got, other) {
					return false
				}
			}
		}
		return true
	})

	// the last ones out close the room: no desktop is left with a call that is over
	require.NoError(t, left.api.LeaveRoomCall(g.ID, ch.ID, started.CallID))
	require.NoError(t, left.api.LeaveCall())
	require.NoError(t, a.api.LeaveRoomCall(g.ID, ch.ID, started.CallID))
	require.NoError(t, a.api.LeaveCall())
	require.NoError(t, b.api.EndRoomCall(g.ID, ch.ID, started.CallID))
	require.NoError(t, b.api.LeaveCall())
	eventually(t, "the room is closed for every desktop", func() bool {
		for _, p := range r.peers {
			if call, ok := roomCall(t, p, g.ID, ch.ID); ok {
				t.Logf("%s still shows the room: %+v", accounts[p], call)
				return false
			}
			if call, ok := cCalls(t, p).ActiveGroupCall(g.ID, ch.ID); ok {
				t.Logf("%s still has the room call: %+v", accounts[p], call)
				return false
			}
			if p.api.GetCallPath().InCall {
				t.Logf("%s is still in a call", accounts[p])
				return false
			}
		}
		return true
	})
	require.Empty(t, a.api.GetCallRoster().CallID)
	require.False(t, a.api.GetCallPath().InCall)
}
