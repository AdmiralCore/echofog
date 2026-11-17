package node

// Photo booth (MSG-BOOTH-1, docs/protocol/v2/photobooth.md): stub, filled in by the next commit.

import (
	"context"
	"errors"
	"time"
)

// boothRooms is the part of the app the booth asks about the room: its switch, and the note to the call.
type boothRooms interface {
	RoomSnapsAllowed(group, room string) bool
	SendRoomSnapNote(ctx context.Context, group, room, callID string, tiles int) error
}

var errBoothNotImplemented = errors.New("booth: not implemented")

type booth struct {
	dir string
	now func() time.Time
}

func newBooth(dir string, now func() time.Time) *booth { return &booth{dir: dir, now: now} }

func (b *booth) snap(ctx context.Context, rc boothRooms, group, room, callID string, tiles int) error {
	return errBoothNotImplemented
}

func (b *booth) save(b64 string) (string, error) { return "", errBoothNotImplemented }

func (b *booth) pathIn(path string) (string, error) { return "", errBoothNotImplemented }
