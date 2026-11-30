package app

import (
	"context"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// GroupBanned is a banned account of a group: its node, as the window names it.
type GroupBanned struct {
	Node string
}

// mayBan: this account may ban in the group: the owner always, anyone else by the permission of
// their role. A banned account is named only to them.
func (a *App) mayBan(id string) bool {
	ms, err := a.GroupMembers(id)
	if err != nil {
		return false
	}
	roles, _ := a.GroupRoles(id)
	for _, m := range ms {
		if !m.Self {
			continue
		}
		if m.Owner {
			return true
		}
		for _, r := range roles {
			if r.ID == m.Role {
				return r.Perms&convlog.PermBan != 0
			}
		}
	}
	return false
}

// GroupBans lists the accounts a group's log bans now, to those who may ban. An account whose key
// is not known cannot be named and is left out.
func (a *App) GroupBans(id string) ([]GroupBanned, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	if !a.mayBan(id) {
		return nil, ErrNoRight
	}
	var out []GroupBanned
	for _, b := range cv.Log().Banned(c) {
		if b.Pub != ([32]byte{}) {
			out = append(out, GroupBanned{Node: nodeHexOfPub(b.Pub)})
		}
	}
	return out, nil
}

// GroupUnban lifts a ban, so the account may join again. Only one who may ban may lift it, and
// only a ban that stands can be lifted.
func (a *App) GroupUnban(ctx context.Context, id, node string) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	if !a.mayBan(id) {
		return ErrNoRight
	}
	var pub [32]byte
	found := false
	for _, b := range cv.Log().Banned(c) {
		if b.Pub != ([32]byte{}) && nodeHexOfPub(b.Pub) == node {
			pub, found = b.Pub, true
		}
	}
	if !found {
		return ErrNoMember
	}
	raw, err := a.memberEvent(cv, c, &convlog.MemberBody{Action: convlog.MemberUnban, Member: pub[:]})
	if err != nil {
		return err
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}
