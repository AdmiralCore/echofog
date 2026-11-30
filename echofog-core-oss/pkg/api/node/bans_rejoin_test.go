package node

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Two desktops over a real session: a is the owner, b is banned, then the ban is lifted. After the unban
// the same link (or a fresh one) lets b back in, and while the ban stands no link does (the owner sends no answer).
func TestRejoinByTheSameLinkAfterAnUnban(t *testing.T) {
	for _, sc := range []string{"same link", "same link, tried while banned", "fresh link after the unban", "leave the space, then the same link"} {
		t.Run(sc, func(t *testing.T) {
			a, b := newV2Pair(t)
			befriend(t, a, b)
			g, err := a.api.CreateGroup("Пространство", "", "private")
			require.NoError(t, err)
			inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
			require.NoError(t, err)
			_, err = b.api.JoinGroup(inv.Link)
			require.NoError(t, err)
			line := func(p *v2Peer) (GroupDTO, bool) {
				list, err := p.api.ListGroups()
				if err != nil {
					return GroupDTO{}, false
				}
				for _, x := range list {
					if x.ID == g.ID {
						return x, true
					}
				}
				return GroupDTO{}, false
			}
			counts := func(p *v2Peer, n int) bool { x, ok := line(p); return ok && x.Members == n }
			within := func(d time.Duration, f func() bool) bool {
				for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
					if f() {
						return true
					}
				}
				return f()
			}
			both := func() bool {
				x, ok := line(b)
				return ok && x.MyRole != "" && counts(a, 2) && counts(b, 2)
			}
			require.True(t, within(20*time.Second, both), "joined at first")

			require.NoError(t, a.api.RemoveGroupMember(g.ID, b.wantNode(), true))
			require.True(t, within(20*time.Second, func() bool { return counts(a, 1) }), "banned on a")
			learned := within(10*time.Second, func() bool { x, ok := line(b); return !ok || x.MyRole == "" })
			bans, err := a.api.GroupBans(g.ID)
			require.NoError(t, err)
			require.Equal(t, []string{b.wantNode()}, bans)
			x0, listed := line(b)
			t.Logf("after the ban: b learned=%v listed=%v role=%q members=%d", learned, listed, x0.MyRole, x0.Members)

			if sc == "same link, tried while banned" {
				_, err := b.api.JoinGroup(inv.Link)
				in := within(5*time.Second, func() bool { return counts(a, 2) })
				t.Logf("while banned: err=%v, let in=%v", err, in)
				require.False(t, in, "let in while banned")
			}

			require.NoError(t, a.api.UnbanGroupMember(g.ID, b.wantNode()))
			bans, err = a.api.GroupBans(g.ID)
			require.NoError(t, err)
			require.Empty(t, bans)
			time.Sleep(2 * time.Second)

			link := inv.Link
			switch sc {
			case "fresh link after the unban":
				fresh, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
				require.NoError(t, err)
				link = fresh.Link
			case "leave the space, then the same link":
				t.Logf("leave: %v", b.api.LeaveGroup(g.ID))
			}
			info, err := b.api.JoinGroup(link)
			ok := within(30*time.Second, both)
			x, _ := line(b)
			t.Logf("join after the unban: err=%v role-at-once=%q | let in=%v, b role=%q members=%d, a counts two=%v", err, info.MyRole, ok, x.MyRole, x.Members, counts(a, 2))
			if !ok {
				t.Errorf("not back in 30 s after the ban was lifted")
			}
		})
	}
}
