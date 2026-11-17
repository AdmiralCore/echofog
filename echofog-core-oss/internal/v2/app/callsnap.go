package app

import (
	"context"
	"errors"
)

// Photo booth (MSG-BOOTH-1, docs/protocol/v2/photobooth.md): stub, filled in by the next commit.

// ErrSnapsOff reports a room that has turned the photo booth off.
var ErrSnapsOff = errors.New("app: the photo booth is off in this room")

// SnapNote is what the screen is told: somebody took a snapshot of this many tiles.
type SnapNote struct {
	Tiles int `json:"tiles"`
}

// SendRoomSnapNote tells the room's call that this node took a snapshot.
func (a *App) SendRoomSnapNote(ctx context.Context, group, room, callID string, tiles int) error {
	return errors.New("app: not implemented")
}

// RoomSnapsAllowed says whether the room allows the photo booth.
func (a *App) RoomSnapsAllowed(group, room string) bool { return true }

// RoomSnapsAllowedFor says whether the photo booth is allowed in the call the call layer knows by id.
func (a *App) RoomSnapsAllowedFor(callLayerID string) bool { return true }
