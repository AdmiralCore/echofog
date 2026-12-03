package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode"
)

// The media of the look of a group: a file of the group (docs/protocol/v2/group-look.md §5). It travels as every
// file of the group does: a message of the group log carries it, the bytes come over files/2 from the author.
// The core of the log does not check that the look's file id names a file of this group; this layer does, when it
// gives the bytes out.

// MaxLookFile is the largest picture or video of a look.
const MaxLookFile = 25 << 20

// ErrLookFile is the one answer for every file that is not the media of the current look of this group; it
// says nothing about why.
var ErrLookFile = errors.New("app: no such look file")

// lookFileDir is where the bytes of the media this node put in a group are kept (the source of a file that is
// served). It is under the download directory.
const lookFileDir = "grouplook"

// LookFileKind says what the bytes are by their signature: "image" (PNG, JPEG, GIF, WebP), "video" (MP4 and
// QuickTime, WebM and Matroska) or "" (anything else, SVG and HTML included).
func LookFileKind(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte{0x89, 'P', 'N', 'G', 0x0d, 0x0a, 0x1a, 0x0a}),
		bytes.HasPrefix(b, []byte{0xff, 0xd8, 0xff}),
		bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")),
		len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP")):
		return "image"
	case len(b) >= 12 && bytes.Equal(b[4:8], []byte("ftyp")),
		bytes.HasPrefix(b, []byte{0x1a, 0x45, 0xdf, 0xa3}):
		return "video"
	}
	return ""
}

// lookFileName makes a name that is safe to put in a path and in a message: letters, digits, dot, dash, underscore.
func lookFileName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	var b strings.Builder
	for _, r := range name {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r) || r == '.' || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
		if b.Len() >= 64 {
			break
		}
	}
	s := strings.Trim(b.String(), ".")
	if s == "" {
		return "look"
	}
	return s
}

// PutGroupLookFile puts the media of a look in the files of the group (a message in its main channel carries it)
// and gives its file id (hex), which SetGroupLook then names. It takes the right to publish the look, a size of at
// most MaxLookFile and a picture or a video by its signature.
func (a *App) PutGroupLookFile(ctx context.Context, group, name string, data []byte) (string, error) {
	if a.cfg.Files == nil {
		return "", ErrFilesOff
	}
	r, err := a.GroupRights(group, "")
	if err != nil {
		return "", err
	}
	if !r.Info {
		return "", ErrNoRight
	}
	if len(data) > MaxLookFile {
		return "", ErrFileTooLarge
	}
	if LookFileKind(data) == "" {
		return "", ErrBadFile
	}
	dir := filepath.Join(a.cfg.FileDir, lookFileDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", ErrBadFile
	}
	var salt [6]byte
	_, _ = rand.Read(salt[:])
	path := filepath.Join(dir, hex.EncodeToString(salt[:])+"-"+lookFileName(name))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", ErrBadFile
	}
	t, err := a.sendGroupFile(ctx, group, "", "", path, true)
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return t.ID, nil
}

// GetGroupLookFile gives the bytes of the media of the current look of the group. It does so only when fid is the
// file the current look names, a file this group's log carries, of at most MaxLookFile bytes and a picture or a
// video by its signature; anything else is ErrLookFile, whatever the reason. A file that has not arrived yet is
// asked for through the files of the group and answered with nil, nil: the screen shows the look without it.
func (a *App) GetGroupLookFile(ctx context.Context, group, fid string) ([]byte, error) {
	fid = strings.ToLower(fid)
	if raw, err := hex.DecodeString(fid); err != nil || len(raw) != 16 {
		return nil, ErrLookFile
	}
	_, cv, c, _, err := a.grp(group)
	if err != nil {
		return nil, ErrLookFile
	}
	l := cv.Log()
	if look, ok := l.GroupLook(c); !ok || look.Fid != fid {
		return nil, ErrLookFile
	}
	// the file is the one the author of the look put in as a service message; a message of anyone else that names
	// the same file id is not it (LookAttachment skips it)
	ref, ok := l.LookAttachment(c)
	if !ok || ref.Msg.File == nil || ref.Msg.File.ID != fid {
		return nil, ErrLookFile
	}
	x, err := a.GetFileTransfer(fid)
	if err != nil || x.Group != group || x.Size <= 0 || x.Size > MaxLookFile {
		return nil, ErrLookFile
	}
	// the transfer must be that message's file: its root, and for a received one its sender (a transfer made from
	// another member's message with this id does not stand in for it)
	if !a.transferIs(fid, ref.Root, ref.Msg.Author) {
		return nil, ErrLookFile
	}
	if x.Dir == DirIn && x.State != FileDone {
		if x.State == FileOffered {
			_, _ = a.AcceptFile(fid) // asks the author for it; the screen asks again later
		}
		return nil, nil
	}
	path, err := a.FileTransferPath(fid)
	if err != nil {
		return nil, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil // removed from this device (the cache): not here
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxLookFile+1))
	if err != nil || len(b) > MaxLookFile || LookFileKind(b) == "" {
		return nil, ErrLookFile
	}
	return b, nil
}

// transferIs says whether the transfer fid is the file of the message of author with the Merkle root root: the
// same root, and, for a file received from another node, the node of that author.
func (a *App) transferIs(fid string, root [32]byte, author string) bool {
	s := &a.fx
	s.mu.Lock()
	x, err := a.get(fid)
	var gotRoot [32]byte
	var dir, peer string
	if err == nil {
		gotRoot, dir, peer = x.offer.Root, x.rec.Dir, x.rec.Peer
	}
	s.mu.Unlock()
	if err != nil || gotRoot != root {
		return false
	}
	if dir != DirIn {
		return true
	}
	node, ok := a.NodeOfPeer(author)
	return ok && node == peer
}
