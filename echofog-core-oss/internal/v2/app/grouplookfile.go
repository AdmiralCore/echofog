package app

import (
	"context"
	"errors"
)

// The media of the look of a group: a file of the group (docs/protocol/v2/group-look.md §5). Stub: the rules come
// with the next commit.

// MaxLookFile is the largest picture or video of a look.
const MaxLookFile = 25 << 20

// ErrLookFile is the one answer for every file that is not the media of the current look of this group; it
// says nothing about why.
var ErrLookFile = errors.New("app: no such look file")

// LookFileKind says what the bytes are by their signature: "image", "video" or "" (anything else).
func LookFileKind(b []byte) string { return "" }

// PutGroupLookFile puts the media of a look in the files of the group and gives its file id (hex).
func (a *App) PutGroupLookFile(ctx context.Context, group, name string, data []byte) (string, error) {
	return "", ErrBadFile
}

// GetGroupLookFile gives the bytes of the media of the current look of the group; nil, nil: not here yet.
func (a *App) GetGroupLookFile(ctx context.Context, group, fid string) ([]byte, error) {
	return nil, ErrLookFile
}
