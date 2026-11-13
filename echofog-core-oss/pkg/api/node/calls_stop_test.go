package node

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// startRoomCallOfTwo puts two desktops in the voice room of a space they both belong to: a starts
// the room's call, b joins it, and both are in the media call and in the room's roster.
func startRoomCallOfTwo(t *testing.T, a, b *v2Peer) (group, room string) {
	t.Helper()
	befriend(t, a, b)
	g, err := a.api.CreateGroup("Команда", "рабочий чат", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "both desktops see the two of the space", func() bool {
		for _, p := range []*v2Peer{a, b} {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 2 {
				return false
			}
		}
		return true
	})
	ch, err := a.api.ChatChannelSave(ChatRef{Kind: "group", ID: g.ID},
		ChannelSpec{ID: "room", Name: "Голосовая", Voice: true})
	require.NoError(t, err)
	eventually(t, "the room is in the channel list of the other desktop", func() bool {
		chs, err := b.api.ChatChannels(ChatRef{Kind: "group", ID: g.ID})
		if err != nil {
			return false
		}
		for _, x := range chs {
			if x.ID == ch.ID {
				return true
			}
		}
		return false
	})

	started, err := a.api.StartRoomCall(g.ID, ch.ID)
	require.NoError(t, err)
	require.NotEmpty(t, started.CallID)
	eventually(t, "the room's call reaches the other desktop", func() bool {
		call, ok := roomCall(t, b, g.ID, ch.ID)
		return ok && call.CallID == started.CallID
	})
	joined, err := b.api.StartRoomCall(g.ID, ch.ID)
	require.NoError(t, err)
	require.Equal(t, started.CallID, joined.CallID)
	_, err = b.api.JoinCall(joined.CallID, joined.Coordinator)
	require.NoError(t, err)
	_, err = a.api.JoinCall(started.CallID, started.Coordinator)
	require.NoError(t, err)
	require.NoError(t, a.api.KeepRoomCallAlive(g.ID, ch.ID, started.CallID, started.Coordinator))
	require.NoError(t, b.api.KeepRoomCallAlive(g.ID, ch.ID, started.CallID, started.Coordinator))
	eventually(t, "both desktops are in the media call", func() bool {
		return hassPeer(a.api.GetCallRoster().Members, peerIDOf(t, b).String()) &&
			hassPeer(b.api.GetCallRoster().Members, peerIDOf(t, a).String())
	})
	return g.ID, ch.ID
}

// StopNode of the desktop that started the room's call ends it for the other one, its room loop
// ends with the node, no signal is encoded with the destroyed device, and the node starts again
// (CALLS-STOP-1).
func TestV2StopNodeEndsTheRoomCallItStarted(t *testing.T) {
	logs := &syncLog{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })

	a, b := newV2Pair(t)
	group, room := startRoomCallOfTwo(t, a, b)
	a.api.v2l.Lock()
	acm := a.api.v2s.calls.Manager()
	a.api.v2l.Unlock()
	logs.Reset() // the scenario is not what this test checks for

	a.api.StopNode()

	require.False(t, a.api.V2Running())
	require.Eventually(t, func() bool { return acm.RoomsAlive() == 0 }, 10*time.Second, 20*time.Millisecond,
		"the room loop ended with the node")
	eventually(t, "the room's call is closed for the other desktop", func() bool {
		_, ok := roomCall(t, b, group, room)
		return !ok && roomCallGone(t, b, group, room)
	})
	// a few room ticks: nothing of the room may go on encoding with the destroyed device
	time.Sleep(500 * time.Millisecond)
	require.NotContains(t, logs.String(), "value is destroyed",
		"the room must not outlive the node it was joined on")

	require.NoError(t, a.api.StartNode(), "the node starts again after it stopped in a call")
	require.True(t, a.api.V2Running())
}

// StopNode of a desktop that joined another one's call is a leave: the owner keeps the room, its
// roster no longer names the stopped member, and the stopped node starts again (CALLS-STOP-1).
func TestV2StopNodeLeavesTheRoomCallOfAnother(t *testing.T) {
	a, b := newV2Pair(t)
	group, room := startRoomCallOfTwo(t, a, b)
	bAccount, bPeer := b.wantNode(), peerIDOf(t, b).String()
	b.api.v2l.Lock()
	bcm := b.api.v2s.calls.Manager()
	b.api.v2l.Unlock()

	b.api.StopNode()

	require.False(t, b.api.V2Running())
	require.Eventually(t, func() bool { return bcm.RoomsAlive() == 0 }, 10*time.Second, 20*time.Millisecond,
		"the guest's room loop ended with the node")
	eventually(t, "the owner keeps the room and the stopped member is out of it", func() bool {
		call, ok := roomCall(t, a, group, room)
		if !ok {
			return false
		}
		for _, m := range call.Members {
			if m == bAccount {
				return false
			}
		}
		return !hassPeer(a.api.GetCallRoster().Members, bPeer)
	})

	require.NoError(t, b.api.StartNode(), "the node starts again after it stopped in a call")
	require.True(t, b.api.V2Running())
}

// roomCallGone says the room's call is not in the live channel list at all (the row of a closed
// call either has no call or reports it over).
func roomCallGone(t *testing.T, p *v2Peer, group, room string) bool {
	t.Helper()
	chs, err := p.api.ChatChannels(ChatRef{Kind: "group", ID: group})
	require.NoError(t, err)
	for _, ch := range chs {
		if ch.ID == room {
			return ch.Call == nil || strings.TrimSpace(ch.Call.CallID) == ""
		}
	}
	return true
}
