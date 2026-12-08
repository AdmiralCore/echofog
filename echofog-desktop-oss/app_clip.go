package main

import (
	"errors"

	"github.com/echofog/echofog-core/pkg/dto"
)

// SendStreamClip cuts the last seconds (1 to 30) of a stream the user watches and offers the clip to
// the contact with this public key as an ordinary file. It refuses when the stream's owner banned
// clips. The button and the preview come with the interface (MSG-REWIND-1b).
func (a *App) SendStreamClip(pubKey string, streamID string, seconds int) (dto.FileTransferDTO, error) {
	nodeAPI := a.getAPI()
	if nodeAPI == nil {
		return dto.FileTransferDTO{}, errors.New("node not started")
	}
	return nodeAPI.SendStreamClip(pubKey, streamID, seconds)
}
