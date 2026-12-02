package node

import (
	"context"
	"encoding/base64"
	"errors"
	"github.com/echofog/echofog-core/pkg/api/v2api"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/call"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// Going back in a stream and clips (MSG-REWIND-1b, docs/protocol/v2/rewind.md): the part of the call layer's
// buffer (MSG-REWIND-1a) the window shows. Nothing here goes to the network but the usual file transfer of a
// clip the person chose to send and a one-line note to the call that a clip was cut.

// RewindStatusDTO is what a viewer's bar shows of a stream's buffer. Supported is false where there is no
// buffer (a phone): the bar is not drawn.
type RewindStatusDTO struct {
	Supported     bool    `json:"supported"`
	WindowSeconds float64 `json:"windowSeconds"` // what the buffer really holds, from the oldest picture to now
	BehindSeconds float64 `json:"behindSeconds"` // how far behind the live stream the picture is
	Rewound       bool    `json:"rewound"`
	Short         bool    `json:"short"`        // the window was shorter than what was asked for
	ClipsAllowed  bool    `json:"clipsAllowed"` // the room and the stream allow clips
	Enabled       bool    `json:"enabled"`
	BudgetMB      int     `json:"budgetMB"`
}

// ClipFileDTO describes a clip that was cut and waits for the person to look at it and decide.
type ClipFileDTO struct {
	Path          string  `json:"path"`
	Seconds       float64 `json:"seconds"`
	Bytes         int64   `json:"bytes"`
	DroppedFrames int     `json:"droppedFrames"`
}

// ErrClipPath refuses a path that is not a clip this node cut.
var ErrClipPath = errors.New("not a clip of this node")

func statusDTO(st call.RewindStatus, gateOK bool) RewindStatusDTO {
	return RewindStatusDTO{
		Supported:     st.Window.Budget > 0 || st.Window.Span > 0 || st.Enabled || st.Rewound,
		WindowSeconds: st.Window.Span.Seconds(),
		BehindSeconds: st.Behind.Seconds(),
		Rewound:       st.Rewound,
		Short:         st.Short,
		ClipsAllowed:  st.Allowed && gateOK,
		Enabled:       st.Enabled,
		BudgetMB:      st.Window.Budget >> 20,
	}
}

// roomClips is the part of the app the clips ask about the room: its switch, and the note to the call.
type roomClips interface {
	RoomClipsAllowedFor(callLayerID string) bool
	SendRoomClipNote(ctx context.Context, group, room, callID, stream string, seconds int) error
}

var _ roomClips = (*app.App)(nil)

func (n *NodeApi) clipRooms() roomClips {
	b, ok := n.backends.call.(*v2CallBackend)
	if !ok {
		return nil
	}
	g, err := b.groupCalls()
	if err != nil {
		return nil
	}
	rc, _ := g.(roomClips)
	return rc
}

// clipGateOK reads the room's switch "clips" for the call the call layer is in.
func (n *NodeApi) clipGateOK(cm *call.CallManager) bool {
	g := n.clipRooms()
	if g == nil {
		return true
	}
	snap, ok := cm.Snapshot()
	if !ok {
		return true
	}
	return g.RoomClipsAllowedFor(snap.CallID)
}

// AttachClipGate puts the room's switch "clips" on the call layer's export: the call layer asks it at every
// export and refuses in the core when the room has clips off (not only in the window). Call it once the call
// layer exists; without a group call layer the gate is open.
func (n *NodeApi) AttachClipGate() {
	cm := n.GetCallManager()
	if cm == nil {
		return
	}
	cm.SetClipGate(func() bool { return n.clipGateOK(cm) })
	cm.SetClipDir(n.privateTemp("clips")) // in the profile, not the shared temporary folder (SEC-REST-1)
}

// StreamRewindStatus is what the bar of a watched stream shows.
func (n *NodeApi) StreamRewindStatus(streamID string) (RewindStatusDTO, error) {
	cm := n.GetCallManager()
	if cm == nil {
		return RewindStatusDTO{}, errors.New("not in a call")
	}
	return statusDTO(cm.RewindState(streamID), n.clipGateOK(cm)), nil
}

// RewindStreamBack plays a watched stream again from about this many seconds before now (from the newest key
// picture at least that far back); the status says how far back it really is.
func (n *NodeApi) RewindStreamBack(streamID string, backSeconds int) (RewindStatusDTO, error) {
	cm := n.GetCallManager()
	if cm == nil {
		return RewindStatusDTO{}, errors.New("not in a call")
	}
	if backSeconds < 1 || backSeconds > 3600 {
		return RewindStatusDTO{}, call.ErrClipLength
	}
	st, err := cm.RewindStream(streamID, time.Duration(backSeconds)*time.Second)
	return statusDTO(st, n.clipGateOK(cm)), err
}

// ReturnStreamLive goes back to the live stream.
func (n *NodeApi) ReturnStreamLive(streamID string) error {
	cm := n.GetCallManager()
	if cm == nil {
		return errors.New("not in a call")
	}
	return cm.ReturnToLive(streamID)
}

// ExportStreamClip cuts the last seconds (1 to 30) of a watched stream into a file for the person to look at. It
// refuses when the room has clips off or the stream is banned, before the buffer is read.
func (n *NodeApi) ExportStreamClip(streamID string, seconds int) (ClipFileDTO, error) {
	cm := n.GetCallManager()
	if cm == nil {
		return ClipFileDTO{}, errors.New("not in a call")
	}
	clip, err := cm.ExportClip(streamID, time.Duration(seconds)*time.Second)
	if err != nil {
		return ClipFileDTO{}, err
	}
	fi, err := os.Stat(clip.Path)
	if err != nil {
		return ClipFileDTO{}, err
	}
	return ClipFileDTO{Path: clip.Path, Seconds: clip.Info.Duration.Seconds(), Bytes: fi.Size(), DroppedFrames: clip.Info.DroppedFrames}, nil
}

// clipInFolder checks that path is a file directly inside the clip folder and returns it cleaned.
func clipInFolder(dir, path string) (string, error) {
	if dir == "" || path == "" {
		return "", ErrClipPath
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", ErrClipPath
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return "", ErrClipPath
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.ContainsRune(rel, filepath.Separator) {
		return "", ErrClipPath
	}
	return abs, nil
}

// ClipChunk reads a piece of a clip for the preview: at most 4 MiB from offset, base64, and the size of the whole
// file. Only a file in the clip folder can be read.
func (n *NodeApi) ClipChunk(path string, offset int64) (string, int64, error) {
	cm := n.GetCallManager()
	if cm == nil {
		return "", 0, errors.New("not in a call")
	}
	abs, err := clipInFolder(cm.ClipDir(), path)
	if err != nil {
		return "", 0, err
	}
	f, err := os.Open(abs)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return "", 0, err
	}
	if offset < 0 || offset > fi.Size() {
		return "", 0, ErrClipPath
	}
	buf := make([]byte, 4<<20)
	k, err := f.ReadAt(buf, offset)
	if err != nil && err != io.EOF {
		return "", 0, err
	}
	return base64.StdEncoding.EncodeToString(buf[:k]), fi.Size(), nil
}

// DiscardClip removes a clip the person did not send.
func (n *NodeApi) DiscardClip(path string) error {
	cm := n.GetCallManager()
	if cm == nil {
		return errors.New("not in a call")
	}
	abs, err := clipInFolder(cm.ClipDir(), path)
	if err != nil {
		return err
	}
	return os.Remove(abs)
}

// SendClipToChat offers a clip the person looked at to a chat as an ordinary file: to a contact (kind "dm", id the
// contact's public key) or to a group (kind "group", id the group's ID). The clip is removed when the offer fails.
// With a group and the room the call is in, the call is told that a clip was made (a note), unless the room has
// clips off: then nothing leaves the device at all.
func (n *NodeApi) SendClipToChat(kind, id, path, room, callID, streamID string, seconds int) error {
	cm := n.GetCallManager()
	if cm == nil {
		return errors.New("not in a call")
	}
	abs, err := clipInFolder(cm.ClipDir(), path)
	if err != nil {
		return err
	}
	if !n.clipGateOK(cm) {
		return call.ErrClipsForbidden // the room turned clips off after the cut: nothing is sent
	}
	var sendErr error
	switch kind {
	case "dm":
		_, sendErr = n.SendFile(id, abs)
	case "group":
		_, sendErr = n.SendGroupFile(id, "", "", abs)
	default:
		sendErr = errors.New("unknown chat")
	}
	if sendErr != nil {
		_ = os.Remove(abs)
		return sendErr
	}
	if kind == "group" && room != "" {
		if rc := n.clipRooms(); rc != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = rc.SendRoomClipNote(ctx, id, room, callID, streamID, seconds) // a note: the file is already on its way
		}
	}
	return nil
}

func clipStream(c *app.ClipNote) string { return v2api.ClipStream(c) }

func clipSeconds(c *app.ClipNote) int { return v2api.ClipSeconds(c) }
