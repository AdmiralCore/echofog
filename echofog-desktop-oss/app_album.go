package main

import (
	"errors"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// SendPickedAlbum sends 2 to 10 chosen pictures or videos (by their tickets) as one album with one caption: to a
// contact ("dm" with a public key) or to a group ("group" with its ID, in a channel or a thread).
func (a *App) SendPickedAlbum(kind, id, channel, thread string, tokens []string, caption string) error {
	return errors.New("not built")
}

// TransferPicture is a received (or sent) picture as a data URL for the window; the window names a transfer, never
// a path.
func (a *App) TransferPicture(id string) (string, error) {
	return "", errors.New("not built")
}

// maxViewPicture is the largest picture the window is given to draw.
const maxViewPicture = 24 << 20

// pictureDataURL reads a picture file as a data URL; anything that is not a picture by its content is refused.
func pictureDataURL(path string) (string, error) {
	return "", errors.New("not built")
}

// PickFiles lets the user choose files for a chat and answers a ticket for each. Nil without error: the dialog was
// closed.
func (a *App) PickFiles(kind, id string) ([]PickedFile, error) {
	return nil, errors.New("not built")
}

var _ = api.GroupMessageDTO{}
