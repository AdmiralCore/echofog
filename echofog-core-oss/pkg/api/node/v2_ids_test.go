package node

import (
	"testing"

	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/require"
)

// On protocol 2 "my ID" is the node ID: the one authors, reactions, members and contacts carry. The
// call layer keeps naming its members by device; the roster says whose account each device is.

func TestV2OwnIDIsTheNodeID(t *testing.T) {
	a := newV2Peer(t, "a")
	a.other = a
	require.Equal(t, a.wantNode(), a.api.GetMyID(), "before the node starts")
	a.start()
	require.Equal(t, a.wantNode(), a.api.GetMyID())

	g, err := a.api.CreateGroup("Свой ID", "", "private")
	require.NoError(t, err)
	ms, err := a.api.ListGroupMembers(g.ID)
	require.NoError(t, err)
	require.Len(t, ms, 1)
	require.Equal(t, ms[0].PeerID, a.api.GetMyID(), "the same ID the members of a group carry")
}

func TestV2RosterOfARunningNodeNamesOwnAccount(t *testing.T) {
	a := newV2Peer(t, "a")
	a.other = a
	a.start()
	_, err := a.api.JoinCall("invite-secret", "")
	require.NoError(t, err)
	defer func() { _ = a.api.LeaveCall() }()

	r := a.api.GetCallRoster()
	require.NotEqual(t, a.api.GetMyID(), r.Self, "a call member stays named by its device")
	require.Contains(t, r.People, dto.CallMemberDTO{Peer: r.Self, Node: a.api.GetMyID()})
}

func TestCallPeopleKeepTwoDevicesOfOneAccount(t *testing.T) {
	phone, desk, unknown := types.PeerID{1}, types.PeerID{2}, types.PeerID{3}
	node := func(d types.PeerID) (string, bool) {
		if d == unknown {
			return "", false
		}
		return "account", true
	}
	require.Equal(t, []dto.CallMemberDTO{
		{Peer: phone.String(), Node: "account"},
		{Peer: desk.String(), Node: "account"},
	}, callPeople([]types.PeerID{phone, desk, unknown, phone}, node), "each device once; a stranger is left out")
	require.Empty(t, callPeople([]types.PeerID{phone}, nil), "no resolver, no names")
}
