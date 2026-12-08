package node

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// v2InviteLink makes an invitation of a space; the link of a client without a listener is handed
// out once its entry node holds the way to it.
func v2InviteLink(t *testing.T, p *v2Peer, group string, approval bool) string {
	t.Helper()
	var inv GroupInviteDTO
	var err error
	require.Eventually(t, func() bool {
		inv, err = p.api.GroupInviteCreate(group, GroupInviteSpec{Hours: 24, Approval: approval})
		return err == nil
	}, 30*time.Second, 500*time.Millisecond, "an invitation of a client without a listener")
	require.NoError(t, err)
	return inv.Link
}

func v2Members(p *v2Peer, group string) int {
	ms, err := p.api.ListGroupMembers(group)
	if err != nil {
		return 0
	}
	return len(ms)
}

// The invitation link of a space made by a client without a listener leads to it through its entry
// node: a newcomer, also without a listener, gets in, sees the history and the members. With
// approval the request reaches the author.
func TestV2ReachSpaceLinkOfAClient(t *testing.T) {
	entry := newV2Entry(t)
	owner, quick, asked := newV2Client(t, "link-owner"), newV2Client(t, "link-quick"), newV2Client(t, "link-asked")
	for _, p := range []*v2Peer{owner, quick, asked} {
		p.start()
		joinEntry(t, p, entry)
	}
	g, err := owner.api.CreateGroup("Открытая дверь", "", "private")
	require.NoError(t, err)
	_, err = owner.api.SendGroupMessage(g.ID, "до прихода новых")
	require.NoError(t, err)

	link := v2InviteLink(t, owner, g.ID, false)
	require.True(t, strings.HasPrefix(link, "echofog-group:3:"), "a link of a client carries the way to it: %.20s", link)
	require.LessOrEqual(t, len(link), 4096)
	list, err := owner.api.GroupInvites(g.ID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	require.Equal(t, link, list[0].Link, "the list shows the same link")

	_, err = quick.api.JoinGroup(link)
	require.NoError(t, err)
	eventually(t, "the newcomer is in and sees the members", func() bool {
		return v2Members(quick, g.ID) == 2 && v2Members(owner, g.ID) == 2
	})
	eventually(t, "and the history", func() bool {
		return v2HasMessage(quick, ChatRef{Kind: "group", ID: g.ID}, "до прихода новых")
	})

	approval := v2InviteLink(t, owner, g.ID, true)
	_, err = asked.api.JoinGroup(approval)
	require.NoError(t, err)
	var reqs []GroupJoinRequestDTO
	eventually(t, "the request reaches the author", func() bool {
		reqs, err = owner.api.GroupJoinRequests(g.ID)
		return err == nil && len(reqs) == 1
	})
	require.NoError(t, owner.api.GroupJoinDecide(g.ID, reqs[0].PeerID, true))
	eventually(t, "the accepted newcomer is in", func() bool {
		return v2Members(asked, g.ID) == 3 && v2HasMessage(asked, ChatRef{Kind: "group", ID: g.ID}, "до прихода новых")
	})
}
