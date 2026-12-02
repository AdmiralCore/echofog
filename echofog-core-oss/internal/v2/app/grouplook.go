package app

import (
	"context"
	"encoding/hex"
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// The look of a group (docs/protocol/v2/group-look.md): a preset the screen parses, kept in the log of the group.
// The core checks the size and the right only; it does not read the preset.

// GroupLookInfo is the look a group has: the preset the screen parses, the file of the group that holds its
// picture or video, who published it and when (ms). An empty Preset: the group has no look.
type GroupLookInfo struct {
	Preset string `json:"preset"`
	Fid    string `json:"fid,omitempty"`
	By     string `json:"by,omitempty"`
	At     int64  `json:"at,omitempty"`
}

// SetGroupLook publishes the look of a group for everybody: a preset (empty: takes the look away) and the file of
// the group that holds its picture or video (32 hex digits, or empty). It takes the right to change the
// description of the group.
func (a *App) SetGroupLook(ctx context.Context, id, preset, fid string) error {
	var f []byte
	if fid != "" {
		var err error
		if f, err = hex.DecodeString(fid); err != nil || len(f) != 16 {
			return ErrBadGroup
		}
	}
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	raw, _, err := cv.Log().AppendGroupLook(c, []byte(preset), f)
	if err != nil {
		if errors.Is(err, convlog.ErrBadBody) {
			return ErrBadGroup
		}
		return rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}

// GroupLook is the look of a group, as the log has it; an empty Preset when it has none.
func (a *App) GroupLook(id string) (GroupLookInfo, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return GroupLookInfo{}, err
	}
	m, ok := cv.Log().GroupLook(c)
	if !ok {
		return GroupLookInfo{}, nil
	}
	return GroupLookInfo{Preset: string(m.Preset), Fid: m.Fid, By: m.Reg.A, At: m.Reg.TS}, nil
}
