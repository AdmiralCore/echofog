package node

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"
)

// Who is in a voice room of a space, on two desktops over a real session (VOICE-WIRE-1): a member is
// in the room from the announcement of the room's call it sends once its call is up (the window calls
// KeepRoomCallAlive then) until its leave. Both desktops list the same people.
func TestV2VoiceRoomListsWhoIsInIt(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)

	g, err := a.api.CreateGroup("Пространство", "", "private")
	require.NoError(t, err)
	ref := ChatRef{Kind: "group", ID: g.ID}
	room, err := a.api.ChatChannelSave(ref, ChannelSpec{Name: "Комната", Voice: true})
	require.NoError(t, err)
	text, err := a.api.ChatChannelSave(ref, ChannelSpec{Name: "Тексты"})
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "b has the space's voice room", func() bool {
		list, err := b.api.ChatChannels(ref)
		return err == nil && slices.ContainsFunc(list, func(c ChannelDTO) bool { return c.ID == room.ID && c.Voice })
	})
	// A call's announcement goes to the members its sender counts when it is sent, and b can have the
	// room before a has written b in: both must count two before anybody calls.
	for _, p := range []*v2Peer{a, b} {
		eventually(t, "both count two members", func() bool {
			list, err := p.api.ListGroups()
			return err == nil && slices.ContainsFunc(list, func(x GroupDTO) bool { return x.ID == g.ID && x.Members == 2 })
		})
	}

	// who lists the room on one desktop, as sorted node IDs; nil while it cannot be asked
	who := func(p *v2Peer) []string {
		list, err := p.api.GroupVoice(g.ID, room.ID)
		if err != nil {
			return nil
		}
		ids := []string{}
		for _, m := range list {
			ids = append(ids, m.PeerID)
		}
		slices.Sort(ids)
		return ids
	}
	both := []string{a.wantNode(), b.wantNode()}
	slices.Sort(both)
	bothSee := func(want []string, what string) {
		t.Helper()
		eventually(t, what+": on a", func() bool { return slices.Equal(who(a), want) })
		eventually(t, what+": on b", func() bool { return slices.Equal(who(b), want) })
	}

	empty, err := a.api.GroupVoice(g.ID, room.ID)
	require.NoError(t, err, "an empty room is a list with nobody, not an error")
	require.Empty(t, empty)
	_, err = a.api.GroupVoice(g.ID, text.ID)
	require.Error(t, err, "a text channel is no voice room")

	enter := func(p *v2Peer) GroupCall {
		t.Helper()
		c, err := p.api.StartRoomCall(g.ID, room.ID)
		require.NoError(t, err)
		require.NoError(t, p.api.KeepRoomCallAlive(g.ID, room.ID, c.CallID, c.Coordinator))
		return c
	}
	first := enter(a)
	bothSee([]string{a.wantNode()}, "the room has the one who started its call")

	second := enter(b)
	require.Equal(t, first.CallID, second.CallID, "b did not join the call that is going on in the room")
	bothSee(both, "both are in the room")

	require.NoError(t, b.api.LeaveRoomCall(g.ID, room.ID, second.CallID))
	bothSee([]string{a.wantNode()}, "b left")

	require.NoError(t, a.api.LeaveRoomCall(g.ID, room.ID, first.CallID))
	bothSee([]string{}, "the room is empty again")
}
