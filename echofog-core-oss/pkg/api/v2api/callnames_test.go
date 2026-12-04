package v2api_test

import (
	"encoding/base64"
	"testing"

	"github.com/echofog/echofog-core/pkg/api/v2api"
	"github.com/echofog/echofog-core/pkg/dto"
	"github.com/stretchr/testify/require"
)

func TestNameCallPeopleNamesAccountsAndListsUnknownDevices(t *testing.T) {
	face := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2, 3}
	r := dto.CallRosterDTO{
		Self: "dev-me", Coordinator: "dev-host", Members: []string{"dev-a", "dev-b", "dev-me", "dev-x"},
		People: []dto.CallMemberDTO{{Peer: "dev-me", Node: "me"}, {Peer: "dev-a", Node: "node-a"}, {Peer: "dev-b", Node: "node-b"}},
	}
	asked := map[string]bool{}
	v2api.NameCallPeople(&r, func(node string) (string, []byte) {
		asked[node] = true
		if node == "node-a" {
			return "Аня", face
		}
		return "", nil
	})
	require.Equal(t, []dto.CallMemberDTO{
		{Peer: "dev-me", Node: "me"},
		{Peer: "dev-a", Node: "node-a", Name: "Аня", Avatar: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(face)},
		{Peer: "dev-b", Node: "node-b"},
	}, r.People, "the name goes to its own account and to no other")
	require.Equal(t, []string{"dev-x", "dev-host"}, r.Unknown, "devices of no known account, the coordinator too")
	for id := range asked {
		require.Contains(t, []string{"me", "node-a", "node-b"}, id, "only accounts are looked up, never what the call says")
	}
}

func TestNameCallPeopleNeverCallsOwnDeviceUnknown(t *testing.T) {
	r := dto.CallRosterDTO{Self: "dev-me", Coordinator: "dev-me", Members: []string{"dev-me"}}
	v2api.NameCallPeople(&r, func(string) (string, []byte) { return "", nil })
	require.Empty(t, r.Unknown)
}
