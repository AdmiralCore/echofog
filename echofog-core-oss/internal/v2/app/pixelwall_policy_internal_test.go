package app

import (
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

func policyMembers(n int, modAt int) []convlog.GroupMember {
	out := make([]convlog.GroupMember, n)
	for i := range out {
		out[i].Role = convlog.Role{Name: "member", Rank: 10, Perms: convlog.PermSend}
	}
	out[0].Role = convlog.Role{Name: "owner", Rank: 100, Perms: convlog.PermSend | convlog.PermDelete}
	if modAt > 0 {
		out[modAt].Role = convlog.Role{Name: "moderator", Rank: 50, Perms: convlog.PermSend | convlog.PermDelete}
	}
	return out
}

// pixelwall.md §9.3: only an open space of more than 50 members with nobody but the owner who may delete.
func TestALargeOpenSpaceWithoutAModeratorHasNoWall(t *testing.T) {
	cases := []struct {
		name string
		kind string
		ms   []convlog.GroupMember
		want bool
	}{
		{"open, 51, no moderator", GroupOpen, policyMembers(51, 0), true},
		{"open, 50, no moderator", GroupOpen, policyMembers(50, 0), false},
		{"open, 51, a moderator", GroupOpen, policyMembers(51, 7), false},
		{"open, 500, a moderator", GroupOpen, policyMembers(500, 499), false},
		{"open, 500, none", GroupOpen, policyMembers(500, 0), true},
		{"private, 500", GroupPrivate, policyMembers(500, 0), false},
		{"channel, 500", GroupChannel, policyMembers(500, 0), false},
		{"open, 0", GroupOpen, nil, false},
	}
	for _, c := range cases {
		if got := pixelNeedsModerator(c.kind, c.ms); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
