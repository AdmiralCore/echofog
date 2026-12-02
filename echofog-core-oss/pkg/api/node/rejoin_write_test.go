package node

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// Two desktops over a real session: b is taken out of the space by a, drops the line from the list and
// comes back by a fresh link. What b writes right after the link is shown to a and to b itself, the
// first message included, however much old history of b's own has to come back first.
func TestFirstMessageAfterReturningByALinkIsSeen(t *testing.T) {
	for _, sc := range []struct {
		name   string
		old    int
		rounds int
	}{{"short history", 3, 1}, {"long history", 60, 1}, {"second round", 3, 2}} {
		t.Run(sc.name, func(t *testing.T) {
			a, b := newV2Pair(t)
			befriend(t, a, b)
			g, err := a.api.CreateGroup("Пространство", "", "private")
			require.NoError(t, err)
			ref := ChatRef{Kind: "group", ID: g.ID}
			within := func(d time.Duration, f func() bool) bool {
				for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
					if f() {
						return true
					}
				}
				return f()
			}
			shown := func(p *v2Peer, text string) bool {
				page, err := p.api.ChatHistory(ref, "", 500)
				if err != nil {
					return false
				}
				for _, m := range page.Messages {
					if m.Text == text {
						return true
					}
				}
				return false
			}
			listed := func(p *v2Peer) bool {
				list, err := p.api.ListGroups()
				if err != nil {
					return false
				}
				for _, x := range list {
					if x.ID == g.ID && x.MyRole != "" {
						return true
					}
				}
				return false
			}
			join := func() {
				inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1})
				require.NoError(t, err)
				_, err = b.api.JoinGroup(inv.Link)
				require.NoError(t, err)
			}
			join()
			require.True(t, within(20*time.Second, func() bool { return listed(b) }), "joined at first")
			pad := strings.Repeat("я", 1000)
			for i := 0; i < sc.old; i++ {
				_, err := b.api.ChatSend(ref, SendRequest{Text: fmt.Sprintf("old-%d %s", i, pad)})
				require.NoError(t, err)
				_, err = a.api.ChatSend(ref, SendRequest{Text: fmt.Sprintf("a-old-%d %s", i, pad)})
				require.NoError(t, err)
			}
			require.True(t, within(60*time.Second, func() bool { return shown(a, fmt.Sprintf("old-%d %s", sc.old-1, pad)) }), "a has the old history")

			for round := 0; round < sc.rounds; round++ {
				require.NoError(t, a.api.RemoveGroupMember(g.ID, b.wantNode(), false))
				require.True(t, within(20*time.Second, func() bool {
					list, _ := a.api.ListGroups()
					for _, x := range list {
						if x.ID == g.ID {
							return x.Members == 1
						}
					}
					return false
				}), "b is out on a")
				_ = b.api.LeaveGroup(g.ID)
				join()
				first := fmt.Sprintf("r%d-new-first", round)
				// the first send that is accepted: before that the chat is not there yet, an honest error
				var sendErr error
				require.True(t, within(30*time.Second, func() bool {
					_, sendErr = b.api.ChatSend(ref, SendRequest{Text: first})
					return sendErr == nil
				}), "b may write after the link: %v", sendErr)
				second := fmt.Sprintf("r%d-new-second", round)
				time.Sleep(3 * time.Second)
				_, err = b.api.ChatSend(ref, SendRequest{Text: second})
				require.NoError(t, err)
				require.True(t, within(45*time.Second, func() bool { return shown(a, second) }), "a sees the second one")
				require.True(t, within(5*time.Second, func() bool { return shown(a, first) }), "a sees the first one")
				require.True(t, shown(b, first), "b sees the first one itself")
			}
		})
	}
}

// A newcomer let in on a request is written in by the owner, not by themselves. After the decision
// their first message goes through at once and the owner sees it; the same holds for a second round,
// after being taken out and asking again.
func TestFirstMessageAfterAnApprovalIsSeen(t *testing.T) {
	a, b := newV2Pair(t)
	befriend(t, a, b)
	g, err := a.api.CreateGroup("По заявкам", "", "private")
	require.NoError(t, err)
	ref := ChatRef{Kind: "group", ID: g.ID}
	within := func(d time.Duration, f func() bool) bool {
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
			if f() {
				return true
			}
		}
		return f()
	}
	shown := func(p *v2Peer, text string) bool {
		page, err := p.api.ChatHistory(ref, "", 500)
		if err != nil {
			return false
		}
		for _, m := range page.Messages {
			if m.Text == text {
				return true
			}
		}
		return false
	}
	for round := 0; round < 2; round++ {
		inv, err := a.api.GroupInviteCreate(g.ID, GroupInviteSpec{Hours: 1, Approval: true})
		require.NoError(t, err)
		_, err = b.api.JoinGroup(inv.Link)
		require.NoError(t, err)
		require.True(t, within(30*time.Second, func() bool {
			rs, err := a.api.GroupJoinRequests(g.ID)
			return err == nil && len(rs) == 1 && rs[0].PeerID == b.wantNode()
		}), "the request reaches a")
		require.NoError(t, a.api.GroupJoinDecide(g.ID, b.wantNode(), true))
		first := fmt.Sprintf("ap%d-first", round)
		var sendErr error
		require.True(t, within(30*time.Second, func() bool {
			_, sendErr = b.api.ChatSend(ref, SendRequest{Text: first})
			return sendErr == nil
		}), "b may write after the decision: %v", sendErr)
		require.True(t, within(30*time.Second, func() bool { return shown(a, first) }), "a sees it")
		require.True(t, shown(b, first), "b sees it")
		if round == 0 {
			require.NoError(t, a.api.RemoveGroupMember(g.ID, b.wantNode(), false))
			require.True(t, within(20*time.Second, func() bool {
				list, _ := a.api.ListGroups()
				for _, x := range list {
					if x.ID == g.ID {
						return x.Members == 1
					}
				}
				return false
			}), "b is out on a")
			_ = b.api.LeaveGroup(g.ID)
		}
	}
}
