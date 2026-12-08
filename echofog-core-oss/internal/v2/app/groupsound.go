package app

import (
	"context"
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// The sound set of a group's reactions (MSG-SOUNDREACT-1, docs/protocol/v2/soundreact.md). The set is a record of the
// group's log; this is its door for the screen: the sounds, and a manager's change of one.

// GroupSounds is the sounds of a group, in the order of their emoji.
func (a *App) GroupSounds(id string) ([]convlog.Sound, error) {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return nil, err
	}
	return cv.Log().SoundSet(c), nil
}

// GroupSound sets the sound of a reaction emoji of a group (empty audio takes it away). Only a member who may manage
// the group may; a file the receivers would refuse is refused here first.
func (a *App) GroupSound(ctx context.Context, id, emoji string, audio []byte) error {
	_, cv, c, _, err := a.grp(id)
	if err != nil {
		return err
	}
	raw, _, err := cv.Log().AppendSound(c, emoji, audio)
	if err != nil {
		if errors.Is(err, convlog.ErrBadSound) || errors.Is(err, convlog.ErrBadBody) {
			return ErrSoundRequest
		}
		return rightErr(err)
	}
	a.publishGroup(ctx, cv, c, raw)
	return nil
}
