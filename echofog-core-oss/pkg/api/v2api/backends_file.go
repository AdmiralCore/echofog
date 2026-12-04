package v2api

import (
	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/pkg/dto"
)

// The protocol 2 files domain (T11.3d): the methods of fileBackend over the app layer, with the DTO of
// v1 (dto.FileTransferDTO). The event is the one the desktop already emits (file:transfer).

func transferDTO(t app.Transfer) dto.FileTransferDTO {
	return dto.FileTransferDTO{ID: t.ID, Peer: t.Peer, Dir: t.Dir, Name: t.Name, Size: t.Size, Mime: t.Mime, State: t.State, Error: t.Error,
		Path: t.Path, Done: t.Done, Rate: t.Rate, Stalled: t.Stalled, Group: t.Group, Members: t.Members, Delivered: t.Delivered,
		Pinned: t.Pinned, Cleared: t.Cleared, VoiceNote: t.VoiceNote, Created: t.Created.UnixMilli(), Updated: t.Updated.UnixMilli()}
}

func (b *MsgBackend) AcceptFile(id string) (dto.FileTransferDTO, error) {
	t, err := b.app.AcceptFile(id)
	if err != nil {
		return dto.FileTransferDTO{}, Err(err)
	}
	return transferDTO(t), nil
}

func (b *MsgBackend) DeclineFile(id string) error { return Err(b.app.DeclineFile(id)) }

func (b *MsgBackend) CancelFile(id string) error { return Err(b.app.CancelFile(id)) }

func (b *MsgBackend) GetFileTransfer(id string) (dto.FileTransferDTO, error) {
	t, err := b.app.GetFileTransfer(id)
	if err != nil {
		return dto.FileTransferDTO{}, Err(err)
	}
	return transferDTO(t), nil
}

func (b *MsgBackend) ListFileTransfers(peerIDHex string) ([]dto.FileTransferDTO, error) {
	list, err := b.app.ListFileTransfers(peerIDHex)
	if err != nil {
		return nil, Err(err)
	}
	out := make([]dto.FileTransferDTO, 0, len(list))
	for _, t := range list {
		out = append(out, transferDTO(t))
	}
	return out, nil
}

func (b *MsgBackend) FileTransferPath(id string) (string, error) {
	p, err := b.app.FileTransferPath(id)
	return p, Err(err)
}

func (b *MsgBackend) DownloadDir() string { return b.app.DownloadDir() }

// OnFileTransfer calls cb whenever a transfer changes; the returned function stops it.
func (b *MsgBackend) OnFileTransfer(cb func(dto.FileTransferDTO)) func() {
	if cb == nil {
		return func() {}
	}
	return b.app.OnFileTransfer(func(t app.Transfer) { cb(transferDTO(t)) })
}

// SendAlbum sends 2 to 10 pictures or videos to a contact as one album.
func (b *MsgBackend) SendAlbum(pubKeyHex string, paths []string, caption string) error {
	ctx, cancel := Ctx()
	defer cancel()
	return Err(AsContact(pubKeyHex, func(node string) error {
		_, err := b.app.SendAlbum(ctx, node, paths, caption)
		return err
	}))
}

// SendGroupAlbum posts an album in a group, to the channel and the thread the caller names.
func (b *MsgBackend) SendGroupAlbum(groupID, channel, thread string, paths []string, caption string) error {
	ctx, cancel := Ctx()
	defer cancel()
	_, err := b.app.SendGroupAlbum(ctx, groupID, channel, thread, paths, caption)
	return Err(err)
}

// SendFile offers a file to a contact. The argument is the contact's node ID (the key of its account
// is taken too, as v1 took it).
func (b *MsgBackend) SendFile(pubKeyHex string, path string) (dto.FileTransferDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	var t app.Transfer
	err := AsContact(pubKeyHex, func(node string) (err error) {
		t, err = b.app.SendFile(ctx, node, path)
		return err
	})
	if err != nil {
		return dto.FileTransferDTO{}, Err(err)
	}
	return transferDTO(t), nil
}

// SendGroupFile posts a file in a group (T11.3e): in the channel and the thread the caller names.
func (b *MsgBackend) SendGroupFile(groupID, channel, thread, path string) (GroupMessageDTO, error) {
	ctx, cancel := Ctx()
	defer cancel()
	t, err := b.app.SendGroupFile(ctx, groupID, channel, thread, path)
	if err != nil {
		return GroupMessageDTO{}, Err(err)
	}
	var self string
	if ms, merr := b.app.GroupMembers(groupID); merr == nil {
		for _, m := range ms {
			if m.Self {
				self = m.Node
			}
		}
	}
	return GroupMessageDTO{ID: t.ID, GroupID: groupID, Sender: self, Text: t.Name, Timestamp: t.Created.UnixMilli(), IsMine: true, Verified: true,
		File: &GroupFileDTO{ID: t.ID, Name: t.Name, Size: t.Size, Mime: t.Mime, Channel: channel, Thread: thread}}, nil
}
