package v2api

import (
	"github.com/echofog/echofog-core/pkg/dto"
)

// PendingFile answers ErrNotBuilt for the file domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type PendingFile struct{}

func (PendingFile) AcceptFile(id string) (dto.FileTransferDTO, error) {
	return dto.FileTransferDTO{}, ErrNotBuilt
}

func (PendingFile) CancelFile(id string) error {
	return ErrNotBuilt
}

func (PendingFile) DeclineFile(id string) error {
	return ErrNotBuilt
}

func (PendingFile) DownloadDir() string {
	return ""
}

func (PendingFile) FileTransferPath(id string) (string, error) {
	return "", ErrNotBuilt
}

func (PendingFile) GetFileTransfer(id string) (dto.FileTransferDTO, error) {
	return dto.FileTransferDTO{}, ErrNotBuilt
}

func (PendingFile) ListFileTransfers(peerIDHex string) ([]dto.FileTransferDTO, error) {
	return nil, ErrNotBuilt
}

func (PendingFile) OnFileTransfer(cb func(dto.FileTransferDTO)) func() {
	return nil
}

func (PendingFile) SendAlbum(pubKeyHex string, paths []string, caption string) error {
	return ErrNotBuilt
}

func (PendingFile) SendGroupAlbum(groupID, channel, thread string, paths []string, caption string) error {
	return ErrNotBuilt
}

func (PendingFile) SendFile(pubKeyHex string, path string) (dto.FileTransferDTO, error) {
	return dto.FileTransferDTO{}, ErrNotBuilt
}

func (PendingFile) SendGroupFile(groupID, channel, thread, path string) (GroupMessageDTO, error) {
	return GroupMessageDTO{}, ErrNotBuilt
}
