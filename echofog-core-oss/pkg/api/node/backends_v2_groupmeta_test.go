package node

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/stretchr/testify/require"
)

func TestV2GroupMetaRightReachesTheScreen(t *testing.T) {
	e := app.ConvEntry{Ref: app.ChatRef{Kind: app.KindGroup, ID: "g"}}
	require.True(t, canOf(e, convlog.Rights{Member: true, Info: true}, true).Info)
	require.False(t, canOf(e, convlog.Rights{Member: true, Manage: true, Roles: true}, true).Info,
		"managing channels and roles does not give the right to rename")
}

// spaceLine is what a desktop shows of a space: its line in the list of groups and in the list of chats.
func spaceLine(t *testing.T, p *v2Peer, id string) (group GroupDTO, chat ConversationDTO) {
	t.Helper()
	gs, err := p.api.ListGroups()
	require.NoError(t, err)
	for _, g := range gs {
		if g.ID == id {
			group = g
		}
	}
	cs, err := p.api.Conversations()
	require.NoError(t, err)
	for _, c := range cs {
		if c.Ref.ID == id {
			chat = c
		}
	}
	return group, chat
}

// Two desktops over their real runtimes: the owner renames a space and the member sees the new name
// and description within 5 seconds; the member without the right is refused and nothing changes.
func TestV2GroupMetaTwoDesktops(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	g, err := a.api.CreateGroup("Команда", "рабочий чат", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	_, err = b.api.JoinGroup(inv.Link)
	require.NoError(t, err)
	eventually(t, "both are in the space", func() bool {
		for _, p := range []*v2Peer{a, b} {
			ms, err := p.api.ListGroupMembers(g.ID)
			if err != nil || len(ms) != 2 {
				return false
			}
		}
		return true
	})

	require.NoError(t, a.api.SaveSpaceMeta(g.ID, "Новое имя", "новое описание"))
	require.Eventually(t, func() bool {
		group, chat := spaceLine(t, b, g.ID)
		return group.Title == "Новое имя" && group.Description == "новое описание" &&
			chat.Name == "Новое имя" && chat.Title == "Новое имя" && chat.Description == "новое описание"
	}, 5*time.Second, 50*time.Millisecond, "the member sees the new name and description within 5 s")
	_, chat := spaceLine(t, a, g.ID)
	require.Equal(t, "Новое имя", chat.Name)
	require.True(t, chat.Can.Info, "the owner may rename")

	_, chat = spaceLine(t, b, g.ID)
	require.False(t, chat.Can.Info, "a member may not rename")
	err = b.api.SaveSpaceMeta(g.ID, "чужое имя", "")
	require.Error(t, err)
	require.Equal(t, v2Err(app.ErrNoRight).Error(), err.Error(), "the refusal is the one about rights")
	for _, p := range []*v2Peer{a, b} {
		group, _ := spaceLine(t, p, g.ID)
		require.Equal(t, "Новое имя", group.Title)
		require.Equal(t, "новое описание", group.Description)
	}
}
