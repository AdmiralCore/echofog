package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/files"
)

// An album is 2 to MaxAlbum pictures or videos with one caption (docs/protocol/v2/album.md). It adds nothing to the
// protocol: in a group it is as many attachment messages under one id in their metadata, in a direct chat as many
// file offers and one message that names them.

// MaxAlbum is the most pictures and videos one album holds.
const MaxAlbum = 10

// albumWindow is how long after its first file an album may take further files past the slow mode of a channel.
const albumWindow = 30 * time.Second

var (
	// ErrAlbumSize reports an album of fewer than 2 or more than MaxAlbum files.
	ErrAlbumSize = errors.New("app: an album is 2 to 10 pictures or videos")
	// ErrAlbumKind reports a file in an album that is not a picture or a video.
	ErrAlbumKind = errors.New("app: only pictures and videos make an album")
)

// groupAlbumTag and dmAlbumTag are the "album" block of a message's metadata.
type groupAlbumTag struct {
	ID string `json:"id"`
	I  int    `json:"i"`
	N  int    `json:"n"`
}

type dmAlbumTag struct {
	Fids  []string `json:"fids"`
	NoCap bool     `json:"nocap,omitempty"`
}

func albumMetadata(tag any) string {
	b, _ := json.Marshal(map[string]any{"album": tag})
	return string(b)
}

func albumIDOf(metadata string) string {
	var m struct {
		Album *groupAlbumTag `json:"album"`
	}
	if json.Unmarshal([]byte(metadata), &m) != nil || m.Album == nil {
		return ""
	}
	return m.Album.ID
}

// checkAlbum is what can be refused before any file is read.
func checkAlbum(paths []string, caption string) error {
	if len(paths) < 2 || len(paths) > MaxAlbum {
		return ErrAlbumSize
	}
	for _, p := range paths {
		if !isPictureOrVideo(filepath.Base(p), "") {
			return ErrAlbumKind
		}
	}
	if len(caption) > MaxMessageText {
		return ErrMessageTooLong
	}
	return nil
}

type prepared struct {
	sh  files.Share
	src io.Closer
}

func closeAll(ps []prepared) {
	for _, p := range ps {
		if p.src != nil {
			_ = p.src.Close()
		}
	}
}

// prepareAll reads and hashes every file before anything is posted: one bad file refuses the album whole.
func (a *App) prepareAll(paths []string, recipients [][32]byte) ([]prepared, error) {
	out := make([]prepared, 0, len(paths))
	for _, path := range paths {
		sh, src, err := a.prepare(path, "", recipients)
		if err != nil {
			closeAll(out)
			return nil, err
		}
		out = append(out, prepared{sh, src})
	}
	return out, nil
}

// SendGroupAlbum posts 2 to MaxAlbum pictures or videos in a group as one album with one caption, to the channel and
// the thread the sender chose. It is one step of the channel's slow mode. On an error after the first file the
// transfers already posted are returned with it.
func (a *App) SendGroupAlbum(ctx context.Context, group, channel, thread string, paths []string, caption string) ([]Transfer, error) {
	caption = strings.TrimSpace(caption)
	if err := checkAlbum(paths, caption); err != nil {
		return nil, err
	}
	g, err := a.groupFileGate(group, channel, thread)
	if err != nil {
		return nil, err
	}
	// refused here, before the files are read, when the channel holds the sender back anyway
	if g.root.IsZero() {
		if err := a.slowWait(g.cv, g.c, channel); err != nil {
			return nil, err
		}
	}
	a.sweep()
	ps, err := a.prepareAll(paths, nil)
	if err != nil {
		return nil, err
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		closeAll(ps)
		return nil, err
	}
	id := hex.EncodeToString(raw[:])
	// made before the first message, as the hashes are: the window past slow mode covers only the writing
	thumbs := make([]*thumbTag, len(paths))
	for i, path := range paths {
		thumbs[i] = thumbOfFile(path, GroupThumbBytes)
	}
	var sent []Transfer
	for i, p := range ps {
		text := p.sh.Offer.Name
		if i == 0 && caption != "" {
			text = caption
		}
		t, err := a.postAlbumItem(ctx, g, groupFile{path: paths[i], sh: p.sh, src: p.src, text: text,
			meta: albumMetadata(groupAlbumTag{ID: id, I: i, N: len(ps)}), thumb: thumbs[i]}, id)
		if err != nil {
			closeAll(ps[i+1:])
			return sent, err
		}
		sent = append(sent, t)
	}
	return sent, nil
}

// postAlbumItem posts one prepared file of the album id, if slow mode lets it. It owns f.src.
func (a *App) postAlbumItem(ctx context.Context, g fileGate, f groupFile, id string) (Transfer, error) {
	if g.root.IsZero() {
		if err := a.slowWaitAlbum(g.cv, g.c, g.channel, id); err != nil {
			_ = f.src.Close()
			return Transfer{}, err
		}
	}
	t, _, err := a.postGroupFile(ctx, g, f)
	return t, err
}

// sendAlbumItem posts one file of a group album.
func (a *App) sendAlbumItem(ctx context.Context, group, channel, path, albumID string, i, n int) error {
	g, err := a.groupFileGate(group, channel, "")
	if err != nil {
		return err
	}
	sh, src, err := a.prepare(path, "", nil)
	if err != nil {
		return err
	}
	_, err = a.postAlbumItem(ctx, g, groupFile{path: path, sh: sh, src: src, text: sh.Offer.Name,
		meta: albumMetadata(groupAlbumTag{ID: albumID, I: i, N: n}), thumb: thumbOfFile(path, GroupThumbBytes)}, albumID)
	return err
}

// SendAlbum offers 2 to MaxAlbum pictures or videos to a contact and writes the message of the direct chat that
// makes them an album. If an offer fails, the ones made are taken back and no message is written.
func (a *App) SendAlbum(ctx context.Context, peerHex string, paths []string, caption string) (convlog.Message, error) {
	if a.cfg.Files == nil || a.cfg.Chat == nil {
		return convlog.Message{}, ErrFilesOff
	}
	caption = strings.TrimSpace(caption)
	if err := checkAlbum(paths, caption); err != nil {
		return convlog.Message{}, err
	}
	peer, err := a.contactNode(peerHex)
	if err != nil {
		return convlog.Message{}, err
	}
	peerHex = strings.ToLower(peerHex)
	ref := ChatRef{Kind: KindDM, ID: peerHex}
	a.sweep()
	ps, err := a.prepareAll(paths, [][32]byte{peer})
	if err != nil {
		return convlog.Message{}, err
	}
	if err := a.takeReply(peer, peerHex); err != nil {
		closeAll(ps)
		return convlog.Message{}, err
	}
	if _, err := a.resolve(ctx, ref, true); err != nil {
		closeAll(ps)
		return convlog.Message{}, err
	}
	thumbs := directThumbs(paths)
	var tag dmAlbumTag
	takeBack := func() {
		for _, fid := range tag.Fids {
			_ = a.CancelFile(fid)
		}
	}
	for i, p := range ps {
		t, err := a.publish(ctx, p.sh, p.src, paths[i], peerHex, "", false, p.sh.Offer.Message())
		if err != nil {
			closeAll(ps[i+1:])
			takeBack()
			return convlog.Message{}, err
		}
		tag.Fids = append(tag.Fids, t.ID)
	}
	text := caption
	if text == "" {
		text, tag.NoCap = fmt.Sprintf("Альбом: %d", len(ps)), true
	}
	metadata := albumMetadata(tag)
	if thumbs != nil {
		metadata = withThumb(metadata, thumbs)
	}
	m, err := a.ChatSend(ctx, ref, SendReq{Text: text, Metadata: metadata})
	if err != nil && m.ID == "" {
		takeBack()
	}
	return m, err
}

// CaptionlessAlbum is how many files an album message without a caption names, 0 for any other message. Its stored
// text is the core's own line: a screen says it in its own language until an edit writes a caption.
func CaptionlessAlbum(metadata string) int {
	var m struct {
		Album dmAlbumTag `json:"album"`
	}
	if json.Unmarshal([]byte(metadata), &m) != nil || !m.Album.NoCap {
		return 0
	}
	return len(m.Album.Fids)
}

// albumOpen reports whether the album id may take one more file past slow mode: msgs is the channel's history, newest
// first, as the log pages it. The sender's latest messages are files of that album, fewer than MaxAlbum, the first of
// them at most albumWindow old.
func albumOpen(msgs []convlog.Message, id string, now time.Time) bool {
	n, first := 0, int64(0)
	for _, m := range msgs {
		if !m.Mine {
			continue
		}
		if m.File == nil || albumIDOf(m.Metadata) != id {
			break
		}
		n, first = n+1, m.TS
	}
	return n > 0 && n < MaxAlbum && now.Sub(time.UnixMilli(first)) <= albumWindow
}
