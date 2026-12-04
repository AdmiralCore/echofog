package app

import (
	"context"
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// MaxAlbum is the most pictures and videos one album holds (docs/protocol/v2/album.md).
const MaxAlbum = 10

// albumWindow is how long after its first file an album may take further files past the slow mode of a channel.
const albumWindow = 30 * time.Second

var (
	// ErrAlbumSize reports an album of fewer than 2 or more than MaxAlbum files.
	ErrAlbumSize = errors.New("app: an album is 2 to 10 pictures or videos")
	// ErrAlbumKind reports a file in an album that is not a picture or a video.
	ErrAlbumKind = errors.New("app: only pictures and videos make an album")
)

var errAlbumNotBuilt = errors.New("app: albums are not built")

// SendGroupAlbum posts 2 to MaxAlbum pictures or videos in a group as one album with one caption.
func (a *App) SendGroupAlbum(ctx context.Context, group, channel, thread string, paths []string, caption string) ([]Transfer, error) {
	return nil, errAlbumNotBuilt
}

// SendAlbum offers 2 to MaxAlbum pictures or videos to a contact and writes the message that makes them an album.
func (a *App) SendAlbum(ctx context.Context, peerHex string, paths []string, caption string) (convlog.Message, error) {
	return convlog.Message{}, errAlbumNotBuilt
}

// sendAlbumItem posts one file of a group album.
func (a *App) sendAlbumItem(ctx context.Context, group, channel, path, albumID string, i, n int) error {
	return errAlbumNotBuilt
}

// albumOpen reports whether the album id may take one more file now: msgs is the channel's history, oldest first.
func albumOpen(msgs []convlog.Message, id string, now time.Time) bool {
	return false
}
