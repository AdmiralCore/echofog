package node

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

// The member list carries each member's name, its picture as a data URL and whether it may be added from the space.
func TestV2GroupMemberDTOCarriesNameAvatarAndCanAddContact(t *testing.T) {
	api, f := newMsgApi(t)
	f.roles = []app.GroupRole{
		{ID: "owner", Rank: 100, Perms: convlog.PermAll, Builtin: true},
		{ID: "member", Rank: 10, Builtin: true},
	}
	jpeg := []byte{0xFF, 0xD8, 0xFF, 0xE0, 1, 2}
	f.members = []app.GroupMember{
		{Node: nodeMe, Self: true, Role: "owner", Rank: 100, Owner: true},
		{Node: nodeBob, Role: "member", Rank: 10, Name: "Боб", Avatar: jpeg, CanAddContact: true},
	}
	list, err := api.ListGroupMembers(groupID)
	require.NoError(t, err)
	require.Len(t, list, 2)
	bob := list[1]
	require.Equal(t, "Боб", bob.Name)
	require.True(t, bob.CanAddContact)
	require.Equal(t, "data:image/jpeg;base64,/9j/4AEC", bob.Avatar)
	require.Empty(t, list[0].Avatar)
	require.False(t, list[0].CanAddContact)
}

// Adding a member from the space goes to the app, and the app's refusal comes back.
func TestAddContactFromSpaceReachesTheAppAndV1SaysNotBuilt(t *testing.T) {
	api, f := newMsgApi(t)
	f.fail = nil
	require.NoError(t, api.AddContactFromSpace(groupID, nodeBob))
	f.fail = app.ErrNoPermit
	require.Error(t, api.AddContactFromSpace(groupID, nodeBob))
}
