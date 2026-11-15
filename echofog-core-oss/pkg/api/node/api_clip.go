package node

import (
	"errors"
	"os"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/pkg/dto"
)

type clipExporter interface {
	ExportClip(streamID string, last time.Duration) (call.Clip, error)
}

// sendStreamClip cuts the last seconds of a watched stream and offers the file with send, the way
// every file is offered. A clip that cannot be offered is removed.
func sendStreamClip(exp clipExporter, send func(path string) (dto.FileTransferDTO, error), streamID string, seconds int) (dto.FileTransferDTO, error) {
	clip, err := exp.ExportClip(streamID, time.Duration(seconds)*time.Second)
	if err != nil {
		return dto.FileTransferDTO{}, err
	}
	t, err := send(clip.Path)
	if err != nil {
		_ = os.Remove(clip.Path)
		return dto.FileTransferDTO{}, err
	}
	return t, nil
}

// SendStreamClip cuts the last seconds (1 to 30) of a stream the user watches, picture and sound of
// the stream without the voices of the call, and offers it to the contact as an ordinary file. It
// refuses when the stream's owner banned clips.
func (n *NodeApi) SendStreamClip(pubKeyHex, streamID string, seconds int) (dto.FileTransferDTO, error) {
	cm := n.GetCallManager()
	if cm == nil {
		return dto.FileTransferDTO{}, errors.New("not in a call")
	}
	return sendStreamClip(cm, func(path string) (dto.FileTransferDTO, error) { return n.SendFile(pubKeyHex, path) }, streamID, seconds)
}
