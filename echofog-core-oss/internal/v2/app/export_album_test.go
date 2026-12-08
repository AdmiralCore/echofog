package app

import "context"

// SendAlbumItemForTest posts one more file under the id of an album.
func SendAlbumItemForTest(a *App, ctx context.Context, group, channel, path, albumID string) error {
	return a.sendAlbumItem(ctx, group, channel, path, albumID, MaxAlbum-1, MaxAlbum)
}
