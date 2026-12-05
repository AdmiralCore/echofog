package node

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// INVITE-WEB-V3-1: the invitations of the built app have their https form on the built-in join page.
func TestV2GroupInviteHasAWebLinkByDefault(t *testing.T) {
	a, _ := newV2Pair(t)
	g, err := a.api.CreateGroup("Команда", "", "private")
	require.NoError(t, err)
	inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(inv.WebLink, "https://"+objects.DefaultJoinPage+"/join/#group/"), "web link %.90q", inv.WebLink)
}
