package app

import (
	"context"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// GroupBanned is a banned account of a group: its node, as the window names it.
type GroupBanned struct {
	Node string
}

// GroupBans lists the accounts a group's log bans now (stub: the red commit).
func (a *App) GroupBans(id string) ([]GroupBanned, error) {
	return nil, nil
}

// GroupUnban lifts a ban, so the account may join again (stub: the red commit).
func (a *App) GroupUnban(ctx context.Context, id, node string) error {
	return ErrRequest
}

var _ convlog.GroupBan
