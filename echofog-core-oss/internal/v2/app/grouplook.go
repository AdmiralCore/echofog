package app

import "context"

// The look of a group (docs/protocol/v2/group-look.md). Stub: the rules come with the next commit.

// GroupLookInfo is the look a group has: the preset the screen parses, the file of the group that holds its
// picture or video, who published it and when. An empty Preset: the group has no look.
type GroupLookInfo struct {
	Preset string `json:"preset"`
	Fid    string `json:"fid,omitempty"`
	By     string `json:"by,omitempty"`
	At     int64  `json:"at,omitempty"`
}

// SetGroupLook publishes the look of a group for everybody (the right to change the description).
func (a *App) SetGroupLook(ctx context.Context, id, preset, fid string) error { return ErrBadGroup }

// GroupLook is the look of a group, as the log has it.
func (a *App) GroupLook(id string) (GroupLookInfo, error) { return GroupLookInfo{}, ErrNoGroup }
