package v2api

import (
	"github.com/echofog/echofog-core/pkg/dto"
)

// v2PendingFile answers ErrV2NotBuilt for the file domain until its protocol 2 backend is attached. One stub type
// per backend interface, so that a backend embeds the stubs of its own domain only (E19-2b).
type v2PendingFile struct{}

func (v2PendingFile) AcceptFile(id string) (dto.FileTransferDTO, error) {
	return dto.FileTransferDTO{}, ErrV2NotBuilt
}

func (v2PendingFile) CancelFile(id string) error {
	return ErrV2NotBuilt
}

func (v2PendingFile) DeclineFile(id string) error {
	return ErrV2NotBuilt
}

func (v2PendingFile) DownloadDir() string {
	return ""
}

func (v2PendingFile) FileTransferPath(id string) (string, error) {
	return "", ErrV2NotBuilt
}

func (v2PendingFile) GetFileTransfer(id string) (dto.FileTransferDTO, error) {
	return dto.FileTransferDTO{}, ErrV2NotBuilt
}

func (v2PendingFile) ListFileTransfers(peerIDHex string) ([]dto.FileTransferDTO, error) {
	return nil, ErrV2NotBuilt
}

func (v2PendingFile) OnFileTransfer(cb func(dto.FileTransferDTO)) func() {
	return nil
}

func (v2PendingFile) SendFile(pubKeyHex string, path string) (dto.FileTransferDTO, error) {
	return dto.FileTransferDTO{}, ErrV2NotBuilt
}

func (v2PendingFile) SendGroupFile(groupID, channel, thread, path string) (GroupMessageDTO, error) {
	return GroupMessageDTO{}, ErrV2NotBuilt
}
