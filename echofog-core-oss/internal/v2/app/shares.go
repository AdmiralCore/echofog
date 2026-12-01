package app

import (
	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/convsync"
)

// SharesSpace says whether the account behind a node ID is a member of a space or a group this
// account is in.
func (a *App) SharesSpace(node [32]byte) bool {
	return a.cfg.Groups != nil && node != a.cfg.Self && a.cfg.Groups.together(node)
}

// together says whether some group holds both this account and the one behind node.
func (b *GroupBook) together(node [32]byte) bool {
	for _, id := range b.ids() {
		mine, theirs := false, false
		for _, m := range b.Members(convlog.Group(id)) {
			mine = mine || m == b.cfg.Pub
			theirs = theirs || (m != b.cfg.Pub && convsync.NodeOf(m) == node)
		}
		if mine && theirs {
			return true
		}
	}
	return false
}

// MayLearnAddress says whether a direct path may be tried with the account behind a node ID, which
// shows it this node's address: a contact, or a member of a shared space, and never a blocked one
// (services.md §6.4).
func (a *App) MayLearnAddress(node [32]byte) bool {
	return !a.IsBlocked(node) && (a.IsContact(node) || a.SharesSpace(node))
}
