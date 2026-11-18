package node

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// Photo booth (MSG-BOOTH-1, docs/protocol/v2/photobooth.md). The picture is made by the screen from its own tiles;
// the node does three things: it asks the room (the switch, the sender's rate, the note to the call) before a
// picture may be saved, it writes only a sane PNG into its own folder, and it sends that file as an ordinary file.

const (
	boothMaxTiles   = app.SnapMaxTiles
	boothGrantFor   = 60 * time.Second
	boothMaxPNG     = 8 << 20 // the file
	boothMaxSide    = 4096    // pixels, either way
	boothMaxEncoded = boothMaxPNG/3*4 + 8
)

var (
	// ErrBoothGroupOnly: the booth tells the room, and a call that is no group's has no room to tell.
	ErrBoothGroupOnly = errors.New("booth: only in the call of a group")
	// ErrBoothNoGrant: a picture is saved only after the room was told, once, within a minute.
	ErrBoothNoGrant = errors.New("booth: no snapshot was granted")
	// ErrBoothPicture refuses data that is not a PNG of a sane size.
	ErrBoothPicture = errors.New("booth: not a PNG of a sane size")
	// ErrBoothPath refuses a path that is not a picture this node saved.
	ErrBoothPath = errors.New("booth: not a picture of this node")
)

// boothRooms is the part of the app the booth asks about the room: its switch, and the note to the call.
type boothRooms interface {
	RoomSnapsAllowed(group, room string) bool
	SendRoomSnapNote(ctx context.Context, group, room, callID string, tiles int) error
}

var _ boothRooms = (*app.App)(nil)

type booth struct {
	dir string
	now func() time.Time

	mu    sync.Mutex
	grant time.Time // when the grant ends; the zero time: none
}

func newBooth(dir string, now func() time.Time) *booth {
	if now == nil {
		now = time.Now
	}
	return &booth{dir: dir, now: now}
}

// snap asks the room for a snapshot of tiles tiles: the switch is read here, in the core, and the note goes to the
// call before the picture exists. Only a granted request opens the way to save one picture.
func (b *booth) snap(ctx context.Context, rc boothRooms, group, room, callID string, tiles int) error {
	if tiles < 1 || tiles > boothMaxTiles {
		return fmt.Errorf("booth: %d tiles", tiles)
	}
	if group == "" || rc == nil {
		return ErrBoothGroupOnly
	}
	b.mu.Lock()
	b.grant = time.Time{} // a new request ends the old grant, whatever its answer
	b.mu.Unlock()
	if !rc.RoomSnapsAllowed(group, room) {
		return app.ErrSnapsOff
	}
	if err := rc.SendRoomSnapNote(ctx, group, room, callID, tiles); err != nil {
		return err
	}
	b.mu.Lock()
	b.grant = b.now().Add(boothGrantFor)
	b.mu.Unlock()
	return nil
}

// take uses the grant: it is valid once, until it ends.
func (b *booth) take() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	ok := !b.grant.IsZero() && b.now().Before(b.grant)
	b.grant = time.Time{}
	return ok
}

// save writes the PNG the screen made into the booth folder and returns its path.
func (b *booth) save(b64 string) (string, error) {
	if !b.take() {
		return "", ErrBoothNoGrant
	}
	if len(b64) > boothMaxEncoded {
		return "", ErrBoothPicture
	}
	data, err := base64.StdEncoding.DecodeString(b64)
	if err != nil || len(data) > boothMaxPNG || !sanePNG(data) {
		return "", ErrBoothPicture
	}
	if err := b.ensureDir(); err != nil {
		return "", err
	}
	var id [8]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	path := filepath.Join(b.dir, "booth-"+hex.EncodeToString(id[:])+".png")
	if err := writeNew(path, data); err != nil {
		return "", err
	}
	return path, nil
}

// ensureDir makes the booth folder and refuses one that is a link or not a folder (the temporary folder is shared).
func (b *booth) ensureDir() error {
	if err := os.MkdirAll(b.dir, 0o700); err != nil {
		return err
	}
	st, err := os.Lstat(b.dir)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return ErrBoothPath
	}
	return nil
}

// writeNew writes a file that must not exist yet (no overwrite, no following of a link at that name).
func writeNew(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return err
	}
	return f.Close()
}

// sanePNG checks the signature and the size in the first header: sides 1..4096.
func sanePNG(d []byte) bool {
	if len(d) < 24 || string(d[:8]) != "\x89PNG\r\n\x1a\n" || string(d[12:16]) != "IHDR" {
		return false
	}
	w, h := binary.BigEndian.Uint32(d[16:20]), binary.BigEndian.Uint32(d[20:24])
	return w >= 1 && h >= 1 && w <= boothMaxSide && h <= boothMaxSide
}

// pathIn returns the absolute path of a file that lies directly in the booth folder.
func (b *booth) pathIn(path string) (string, error) {
	if b.dir == "" || path == "" {
		return "", ErrBoothPath
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", ErrBoothPath
	}
	root, err := filepath.Abs(b.dir)
	if err != nil {
		return "", ErrBoothPath
	}
	rel, err := filepath.Rel(root, abs)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") || strings.ContainsRune(rel, filepath.Separator) {
		return "", ErrBoothPath
	}
	if !strings.HasPrefix(rel, "booth-") || !strings.HasSuffix(rel, ".png") {
		return "", ErrBoothPath
	}
	if st, err := os.Lstat(abs); err == nil && !st.Mode().IsRegular() {
		return "", ErrBoothPath // a link or a folder is not a picture of this node
	}
	return abs, nil
}

// boothRooms of the running call layer, nil when there is none.
func (n *NodeApi) boothRooms() boothRooms {
	b, ok := n.backends.call.(*v2CallBackend)
	if !ok {
		return nil
	}
	g, err := b.groupCalls()
	if err != nil {
		return nil
	}
	rc, _ := g.(boothRooms)
	return rc
}

func (n *NodeApi) boothState() *booth {
	n.boothOnce.Do(func() { n.booth = newBooth(filepath.Join(os.TempDir(), "echofog-booth"), nil) })
	return n.booth
}

// BoothSnap asks the room for a snapshot of tiles tiles (1 to 36) of the call of a group, and tells the call. It is
// refused when the room has the booth off or when this node took one less than ten seconds ago; then no picture can be
// saved. Call it before the picture is made.
func (n *NodeApi) BoothSnap(group, room, callID string, tiles int) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return n.boothState().snap(ctx, n.boothRooms(), group, room, callID, tiles)
}

// BoothSavePNG writes the picture the screen made (a PNG, base64) after a granted BoothSnap and returns its path.
func (n *NodeApi) BoothSavePNG(b64 string) (string, error) { return n.boothState().save(b64) }

// DiscardBooth removes a picture that was not sent.
func (n *NodeApi) DiscardBooth(path string) error {
	abs, err := n.boothState().pathIn(path)
	if err != nil {
		return err
	}
	return os.Remove(abs)
}

// ExportBooth copies a picture into the folder of received files and returns where it went.
func (n *NodeApi) ExportBooth(path string) (string, error) {
	abs, err := n.boothState().pathIn(path)
	if err != nil {
		return "", err
	}
	dir := n.node.DownloadDir()
	if dir == "" {
		return "", errors.New("booth: no folder to export to")
	}
	data, err := os.ReadFile(abs)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	out := filepath.Join(dir, "echofog-"+filepath.Base(abs))
	return out, writeNew(out, data)
}

// SendBoothToChat offers a picture to a chat as an ordinary file: "dm" with the contact's key, or "group" with the
// group's ID. The picture is removed when the offer fails.
func (n *NodeApi) SendBoothToChat(kind, id, path string) error {
	abs, err := n.boothState().pathIn(path)
	if err != nil {
		return err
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
	}
	return sendErr
}

// snapTiles is the number a callsnap event carries, 0 for any other event.
func snapTiles(s *app.SnapNote) int {
	if s == nil {
		return 0
	}
	return s.Tiles
}
