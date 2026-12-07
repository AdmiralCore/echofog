package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/pkg/api/types"
)

var (
	// ErrCannotForward reports a message that is not one to pass on: deleted, a line of the app, a call, a move
	// of a game, or one whose metadata this build cannot carry.
	ErrCannotForward = errors.New("app: this message cannot be forwarded")
	// ErrForwardNotLocal reports a file this node does not hold, or no longer holds as it was.
	ErrForwardNotLocal = errors.New("app: the file is not on this device")
	// ErrForwardTooBig reports metadata with no room left for the forward mark.
	ErrForwardTooBig = errors.New("app: the message is too big to forward")
)

const (
	// forwardKey is the metadata member of a forwarded message (docs/protocol/v2/forward.md).
	forwardKey = "fwd"
	// maxForwardName is the longest name a mark carries, in characters.
	maxForwardName = 64
	// maxDrawingMeta is the budget of the metadata of a drawing (doodles.md §7).
	maxDrawingMeta = 4096
	shortID        = 8
)

type forwardMark struct {
	From string `json:"from"`
}

// ChatForward passes the message msgID of src on to dst: its text, its tone or drawing and its file, with a mark that
// names the first author. Nothing in the mark points at src. The rights, the slow mode and the timeouts of dst
// hold as for any message. A file goes out from the copy on this device and is never fetched for the purpose;
// to a contact, whose file offers carry no metadata, the file is offered and the marked caption follows.
func (a *App) ChatForward(ctx context.Context, src ChatRef, msgID string, dst ChatRef) (convlog.Message, error) {
	var none convlog.Message
	m, err := a.ChatMessage(ctx, src, msgID)
	if err != nil {
		return none, err
	}
	if m.Deleted || m.Withheld || m.Silent || (m.Kind != "text" && m.Kind != "file") ||
		(m.Kind == "file" && (m.File == nil || m.File.Root == "")) {
		return none, ErrCannotForward
	}
	c, err := a.resolve(ctx, src, false)
	if err != nil {
		return none, err
	}
	md, err := forwardMetadata(m.Metadata, func() string {
		// a post of a broadcast channel comes from the channel: the card names it, not the admin who typed it
		if cv, _ := a.convs(); cv != nil && src.Channel != "" {
			if ch, ok := cv.Log().ChannelOf(c, src.Channel); ok && ch.Broadcast && ch.Name != "" {
				return ch.Name
			}
		}
		return a.authorName(ctx, c, m)
	})
	if err != nil {
		return none, err
	}
	if m.File == nil {
		return a.ChatSend(ctx, dst, SendReq{Text: m.Text, Metadata: md})
	}
	if a.cfg.Files == nil || a.cfg.Chat == nil {
		return none, ErrFilesOff
	}
	path, err := a.FileTransferPath(m.File.ID)
	if err != nil || path == "" {
		return none, ErrForwardNotLocal
	}
	as := &postedAs{name: m.File.Name, text: m.Text, metadata: md, root: m.File.Root}
	if dst.Kind == KindGroup {
		_, id, err := a.forwardGroupFile(ctx, dst.ID, dst.Channel, "", path, false, as)
		if errors.Is(err, ErrBadFile) {
			err = ErrForwardNotLocal
		}
		if err != nil {
			return none, err
		}
		return a.ChatMessage(ctx, dst, id.String())
	}
	peer, err := a.contactNode(dst.ID)
	if err != nil {
		return none, err
	}
	a.sweep()
	sh, file, err := a.prepareAs(path, "", as, [][32]byte{peer})
	if errors.Is(err, ErrBadFile) {
		err = ErrForwardNotLocal
	}
	if err != nil {
		return none, err
	}
	if err := a.takeReply(peer, dst.ID); err != nil {
		_ = file.Close()
		return none, err
	}
	// the file first: a caption written ahead of a file that then fails would be written again by the repeat
	t, err := a.publish(ctx, sh, file, path, strings.ToLower(dst.ID), "", false, sh.Offer.Message())
	if err != nil {
		return none, err
	}
	caption, err := a.ChatSend(ctx, dst, SendReq{Text: m.Text, Metadata: md})
	if caption.ID == "" {
		_ = a.CancelFile(t.ID)
	}
	return caption, err
}

// forwardMetadata is the metadata of the copy, built from nothing: the tone, an original drawing and the mark
// with the first author's name. Whatever else the source carries stays behind, for it may point back at the
// chat it came from.
func forwardMetadata(src string, name func() string) (string, error) {
	members := map[string]json.RawMessage{}
	if src != "" {
		if err := json.Unmarshal([]byte(src), &members); err != nil || members == nil {
			return "", ErrCannotForward
		}
	}
	// a move of a game means something only in its own thread; a voice message is not forwarded yet
	for _, k := range []string{"phone", "voice"} {
		if _, ok := members[k]; ok {
			return "", ErrCannotForward
		}
	}
	out := map[string]json.RawMessage{}
	var tone string
	if raw, ok := members["tone"]; ok && json.Unmarshal(raw, &tone) == nil {
		out["tone"] = raw
	}
	raw, drawing := members["doodle"]
	if drawing {
		d, err := originalDrawing(raw)
		if err != nil {
			return "", err
		}
		out["doodle"] = d
	}
	var mark forwardMark
	if f, ok := parseMark(members[forwardKey]); ok {
		mark = f // a forward of a forward still names the first author
	} else {
		mark.From = name()
	}
	var err error
	if out[forwardKey], err = encodeJSON(mark); err != nil {
		return "", err
	}
	whole, err := encodeJSON(out)
	if err != nil {
		return "", err
	}
	if len(whole) > convlog.MaxTextLen || (drawing && len(whole) > maxDrawingMeta) {
		return "", ErrForwardTooBig
	}
	return string(whole), nil
}

// originalDrawing is the drawing of a forward: layer 0 with its strokes. A later layer and a drawing kept in a
// file name a message or a transfer of the source chat, so neither is forwarded.
func originalDrawing(raw json.RawMessage) (json.RawMessage, error) {
	var d map[string]json.RawMessage
	if json.Unmarshal(raw, &d) != nil || d == nil {
		return nil, ErrCannotForward
	}
	if _, ok := d["ref"]; ok {
		return nil, ErrCannotForward
	}
	if l, ok := d["layer"]; ok && string(l) != "0" {
		return nil, ErrCannotForward
	}
	out := map[string]json.RawMessage{}
	for _, k := range []string{"v", "layer", "strokes"} {
		if v, ok := d[k]; ok {
			out[k] = v
		}
	}
	return encodeJSON(out)
}

func encodeJSON(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(b.Bytes(), "\n"), nil
}

func parseMark(raw json.RawMessage) (forwardMark, bool) {
	var f forwardMark
	if len(raw) == 0 || json.Unmarshal(raw, &f) != nil || !validForwardName(f.From) {
		return forwardMark{}, false
	}
	return f, true
}

func validForwardName(s string) bool {
	return s != "" && utf8.RuneCountInString(s) <= maxForwardName && strings.IndexFunc(s, unicode.IsControl) < 0
}

// authorName is how the mark names the author of m: the name the author published (in the space of the message,
// else in a space shared with them), else a short ID. The name this device gave a contact is private and is
// never used.
func (a *App) authorName(ctx context.Context, c convlog.Conv, m convlog.Message) string {
	var node string
	if m.Mine {
		if name := a.ownProfile().Name; validForwardName(name) {
			return name
		}
		node = a.selfNodeHex()
	} else {
		node, _ = a.NodeOfPeer(m.Author)
		var peer types.PeerID
		raw, err := hex.DecodeString(m.Author)
		if cv, cerr := a.convs(); err == nil && cerr == nil && len(raw) == len(peer) {
			copy(peer[:], raw)
			spaces := []convlog.Conv{}
			if c.Kind == KindGroup {
				spaces = append(spaces, c)
			}
			if n, ok := nodeOfHex(node); ok && a.cfg.PubOf != nil && a.cfg.Groups != nil {
				if pub, err := a.cfg.PubOf(ctx, n); err == nil && convsync.NodeOf(pub) == n {
					spaces = append(spaces, a.cfg.Groups.SharedGroups(pub)...)
				}
			}
			l := cv.Log()
			for _, s := range spaces {
				if p, ok := l.MemberProfile(s, peer); ok && validForwardName(p.Name) {
					return p.Name
				}
			}
		}
	}
	if len(node) < shortID {
		node = m.Author
	}
	return node[:min(shortID, len(node))]
}
