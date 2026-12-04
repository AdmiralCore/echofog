package v2api

import (
	"testing"

	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/require"
)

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
