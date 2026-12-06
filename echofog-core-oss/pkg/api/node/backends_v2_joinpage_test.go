package node

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// SPACE-WEBLINK-3: the https form of a space invitation is made on the join page the profile chose
// (node.json "join_page"); a text that names no page leaves the build's page.
func TestV2GroupInviteWebLinkFollowsTheJoinPageSetting(t *testing.T) {
	for _, tc := range []struct{ setting, host string }{
		{"join.example.org/echofog", "join.example.org/echofog"},
		{"https://join.example.org", objects.DefaultJoinPage},
	} {
		a, b := newV2Peer(t, "a"), newV2Peer(t, "b")
		a.other, b.other = b, a
		require.NoError(t, updateV2Settings(a.api.v2Dir(), func(s *v2Settings) { s.JoinPage = tc.setting }))
		a.start()
		b.start()
		g, err := a.api.CreateGroup("Команда", "", "private")
		require.NoError(t, err)
		inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
		require.NoError(t, err)
		require.True(t, strings.HasPrefix(inv.WebLink, "https://"+tc.host+"/join/#group/"), "setting %q gave %.90q", tc.setting, inv.WebLink)
	}
}
