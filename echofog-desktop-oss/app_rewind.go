package main

import (
	"errors"

	api "github.com/echofog/echofog-core/pkg/api/node"
)

// Going back in a stream and clips (echofog-core-oss/docs/protocol/v2/rewind.md). The buffer lives in the core
// (MSG-REWIND-1a); these are the calls of the window's bar and clip dialog. A phone has no buffer: the status says
// "not supported" and the bar is not drawn.

func (a *App) rewindAPI() (*api.NodeApi, error) {
	n := a.getAPI()
	if n == nil {
		return nil, errors.New("node not started")
	}
	return n, nil
}

// StreamRewindStatus is what the bar of a watched stream shows: the real window, how far behind, whether clips are allowed.
func (a *App) StreamRewindStatus(streamID string) (api.RewindStatusDTO, error) {
	n, err := a.rewindAPI()
	if err != nil {
		return api.RewindStatusDTO{}, err
	}
	return n.StreamRewindStatus(streamID)
}

// RewindStreamBack plays the stream again from about this many seconds before now.
func (a *App) RewindStreamBack(streamID string, backSeconds int) (api.RewindStatusDTO, error) {
	n, err := a.rewindAPI()
	if err != nil {
		return api.RewindStatusDTO{}, err
	}
	return n.RewindStreamBack(streamID, backSeconds)
}

// ReturnStreamLive goes back to the live stream.
func (a *App) ReturnStreamLive(streamID string) error {
	n, err := a.rewindAPI()
	if err != nil {
		return err
	}
	return n.ReturnStreamLive(streamID)
}

// ExportStreamClip cuts the last seconds (1 to 30) of a watched stream into a file for the preview.
func (a *App) ExportStreamClip(streamID string, seconds int) (api.ClipFileDTO, error) {
	n, err := a.rewindAPI()
	if err != nil {
		return api.ClipFileDTO{}, err
	}
	return n.ExportStreamClip(streamID, seconds)
}

// ClipChunk reads a piece (up to 4 MiB, base64) of a clip for the preview, and the size of the whole file.
func (a *App) ClipChunk(path string, offset int64) (map[string]any, error) {
	n, err := a.rewindAPI()
	if err != nil {
		return nil, err
	}
	b64, size, err := n.ClipChunk(path, offset)
	if err != nil {
		return nil, err
	}
	return map[string]any{"data": b64, "size": size}, nil
}

// DiscardClip removes a clip that was not sent.
func (a *App) DiscardClip(path string) error {
	n, err := a.rewindAPI()
	if err != nil {
		return err
	}
	return n.DiscardClip(path)
}

// SendClipToChat offers a clip to a chat as an ordinary file; "dm" with the contact's key, or "group" with the
// group's ID (and the room and call, so the call is told a clip was cut).
func (a *App) SendClipToChat(kind, id, path, room, callID, streamID string, seconds int) error {
	n, err := a.rewindAPI()
	if err != nil {
		return err
	}
	return n.SendClipToChat(kind, id, path, room, callID, streamID, seconds)
}

// SendRoomClipNote is not a binding: the note goes with SendClipToChat.
