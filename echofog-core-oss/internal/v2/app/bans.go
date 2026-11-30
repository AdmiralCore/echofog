package app

import (
	"context"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// GroupBanned is a banned account of a group: its node, as the window names it.
type GroupBanned struct {
	Node string
}

// GroupBans lists the accounts a group's log bans now. Any member may read the list (the window
// shows it to those who may ban); an account whose key is not known cannot be named and is left out.
func (a *App) GroupBans(id string) ([]GroupBanned, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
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
