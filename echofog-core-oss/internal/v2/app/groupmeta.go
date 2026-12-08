package app

import (
	"context"
	"errors"
	"strings"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// The name and the description of a group (docs/protocol/v2/group-meta.md).

// groupAbout is how a member names a group now: by the record of the log, else by the genesis.
func groupAbout(cv Convs, c convlog.Conv, r groupRec) (name, desc string) {
	if m, ok := cv.Log().GroupMeta(c); ok {
		return m.Name, m.Description
	}
	return r.Genesis.Title, r.Genesis.Description
}

// UpdateGroup changes the name and the description of a group for everybody (manage group). The two
// are written together: the record is the whole value.
func (a *App) UpdateGroup(ctx context.Context, id, name, desc string) error {
	name = strings.TrimSpace(name)
	desc = strings.ReplaceAll(desc, "\r\n", "\n")
	if !convlog.ValidGroupMeta(name, desc) {
		return ErrBadGroup
	}
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	raw, _, err := cv.Log().AppendGroupMeta(c, name, desc)
	if err != nil {
		if errors.Is(err, convlog.ErrBadBody) {
			return ErrBadGroup
		}
		return rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}
