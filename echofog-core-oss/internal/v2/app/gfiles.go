package app

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/convsync"
	"github.com/echofog/echofog-core/internal/v2/files"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// A file in a group is the attachment of a message of the group's log (conversation-log.md §2.5): the
// message names the group, the channel and the thread, the bytes come over files/2 from the author. A node
// never believes what an offer says about where a file belongs: it reads that from its own log
// (services.md §8).

// authAsk is how long the directory may take to name the account behind a requester.
const authAsk = 3 * time.Second

// SendGroupFile posts the file at path in a group, to the channel and the thread the sender chose: a message
// with the file as its attachment goes to the members through the log; the bytes are served to the members
// who may read the message. The sender needs the right to post a file there.
func (a *App) SendGroupFile(ctx context.Context, group, channel, thread, path string) (Transfer, error) {
	return a.sendGroupFile(ctx, group, channel, thread, path, false)
}

// sendGroupFile is SendGroupFile; silent makes the message that carries the file a service message (the media of
// the group's look): it counts as no unread message and is not the last one. The log honours the mark only from an
// author who may publish the look.
func (a *App) sendGroupFile(ctx context.Context, group, channel, thread, path string, silent bool) (Transfer, error) {
	t, _, err := a.sendAttachment(ctx, group, channel, thread, path, attOpts{silent: silent})
	return t, err
}

// attOpts is what a message with a file may say besides the file; empty fields give an ordinary file.
type attOpts struct {
	silent         bool
	text, metadata string // text "" : the name of the file
	mime           string // "" : by the name
	reply          convlog.EventID
	as             *postedAs // a file passed on: its message's name, caption and metadata
}

// postedAs is how a forwarded file is posted: under the name, the caption and the metadata of its message,
// and only if the bytes still have the root that message names.
type postedAs struct{ name, text, metadata, root string }

// forwardGroupFile is sendGroupFile that also names the message it wrote; as is nil for a file of the user's own.
func (a *App) forwardGroupFile(ctx context.Context, group, channel, thread, path string, silent bool, as *postedAs) (Transfer, convlog.EventID, error) {
	return a.sendAttachment(ctx, group, channel, thread, path, attOpts{silent: silent, as: as})
}

func (a *App) sendAttachment(ctx context.Context, group, channel, thread, path string, o attOpts) (Transfer, convlog.EventID, error) {
	var none convlog.EventID
	gate, err := a.groupFileGate(group, channel, thread)
	if err != nil {
		return Transfer{}, none, err
	}
	// a file is a message too: the channel's slow mode holds it back the way it holds a message back
	if gate.root.IsZero() {
		if err := a.slowWait(gate.cv, gate.c, channel); err != nil {
			return Transfer{}, none, err
		}
	}
	a.sweep()
	sh, src, err := a.prepareAs(path, o.mime, o.as, nil)
	if err != nil {
		return Transfer{}, none, err
	}
	text, meta := o.text, o.metadata
	switch {
	case o.as != nil:
		text, meta = o.as.text, o.as.metadata // as the message had them, an empty caption included
	case text == "" || o.silent:
		text = sh.Offer.Name
	}
	file := groupFile{path: path, sh: sh, src: src, text: text, meta: meta, reply: o.reply, silent: o.silent}
	if !o.silent && o.as == nil { // a forwarded message keeps the metadata it had
		file.thumb = thumbOfFile(path, GroupThumbBytes)
	}
	return a.postGroupFile(ctx, gate, file)
}

// fileGate is a place in a group where this node may post a file now (slow mode apart).
type fileGate struct {
	cv                     Convs
	c                      convlog.Conv
	root                   convlog.EventID
	group, channel, thread string
}

func (a *App) groupFileGate(group, channel, thread string) (fileGate, error) {
	if a.cfg.Files == nil {
		return fileGate{}, ErrFilesOff
	}
	_, cv, c, _, err := a.grp(group)
	if err != nil {
		return fileGate{}, err
	}
	l := cv.Log()
	root, err := parseEvent(thread)
	if err != nil {
		return fileGate{}, err
	}
	if l.Closed(c) {
		return fileGate{}, ErrGroupClosed
	}
	if !l.MayPost(c, l.Self(), channel, !root.IsZero(), true) {
		return fileGate{}, ErrNoRight
	}
	return fileGate{cv: cv, c: c, root: root, group: group, channel: channel, thread: thread}, nil
}

// groupFile is a prepared file and the message that is to carry it.
type groupFile struct {
	path       string
	sh         files.Share
	src        io.Closer
	text, meta string
	reply      convlog.EventID
	silent     bool
	thumb      *thumbTag // goes into the metadata of the message
}

// postGroupFile writes the message that carries a prepared file, shares the file and sends the message to the
// members. It owns f.src from here on.
func (a *App) postGroupFile(ctx context.Context, g fileGate, f groupFile) (Transfer, convlog.EventID, error) {
	var none, id convlog.EventID
	sh, l := f.sh, g.cv.Log()
	fid := sh.Offer.FID
	sh.Authorize = a.fileAuth(fid)
	att := &convlog.Attachment{Fid: fid[:], Size: sh.Offer.Size, MerkleRoot: sh.Offer.Root[:], Name: sh.Offer.Name, Mime: sh.Offer.Mime}
	if f.thumb != nil {
		f.meta = withThumb(f.meta, f.thumb)
	}
	// the message is made first: a file the log would refuse is never shared
	var raw []byte
	var err error
	if f.silent {
		raw, id, err = l.AppendSilentAttachment(g.c, g.channel, att, f.text)
	} else {
		raw, id, err = l.AppendAttachmentMeta(g.c, g.channel, att, f.text, f.meta, f.reply, g.root)
	}
	if err != nil {
		if f.src != nil {
			_ = f.src.Close()
		}
		switch {
		case errors.Is(err, convlog.ErrClosed):
			return Transfer{}, none, ErrGroupClosed
		case errors.Is(err, convlog.ErrBadBody):
			return Transfer{}, none, ErrBadFile
		}
		return Transfer{}, none, rightErr(err)
	}
	t, err := a.publish(ctx, sh, f.src, f.path, "", g.group, false, nil, g.channel, g.thread)
	if err != nil {
		return Transfer{}, none, err
	}
	a.publishGroup(ctx, g.cv, g.c, raw)
	return t, id, nil
}

// fileAuth is the rule by which the author serves the bytes of a file posted in a group: to a member of the
// conversation whose log holds the message with that file id, who may read the channel it is in. Asked at
// every request, so a member who was removed, or a message that was deleted, ends the serving.
func (a *App) fileAuth(fid [16]byte) func(node [32]byte) bool {
	return func(node [32]byte) bool {
		if a.cfg.Groups == nil || a.cfg.PubOf == nil || a.cfg.Convs == nil {
			return false
		}
		ctx, cancel := context.WithTimeout(context.Background(), authAsk)
		defer cancel()
		pub, err := a.cfg.PubOf(ctx, node)
		if err != nil || convsync.NodeOf(pub) != node {
			return false
		}
		peer := types.PeerPubKeyToID(pub)
		l := a.cfg.Convs.Log()
		for _, c := range a.cfg.Groups.SharedGroups(pub) {
			if _, ok := l.AttachmentIn(c, fid); !ok {
				continue
			}
			// every member reads every channel of the group (no right to read can be taken away)
			if l.Participant(c, peer) {
				return true
			}
		}
		return false
	}
}

// attOf looks in the logs of the groups this node and the sender are both in for the message that carries the
// offered file. found: some group's log holds a message with that file id; ok: it is the sender's message, it
// names the offered root and size, the sender takes part and may post a file in that channel. pl is where the
// file belongs.
func (a *App) attOf(ctx context.Context, from [32]byte, o files.Offer) (pl place, found, ok bool) {
	if a.cfg.Groups == nil || a.cfg.PubOf == nil || a.cfg.Convs == nil {
		return place{}, false, false
	}
	pub, err := a.cfg.PubOf(ctx, from)
	if err != nil || convsync.NodeOf(pub) != from {
		return place{}, false, false
	}
	peer := types.PeerPubKeyToID(pub)
	l := a.cfg.Convs.Log()
	for _, c := range a.cfg.Groups.SharedGroups(pub) {
		// several messages may name one file id: the offer is the sender's own when any of them is his and fits
		for _, ref := range l.AttachmentsIn(c, o.FID) {
			found = true
			m := ref.Msg
			if m.Author != hex.EncodeToString(peer[:]) || ref.Root != o.Root || uint64(m.File.Size) != o.Size ||
				!l.Participant(c, peer) || !l.MayPost(c, peer, m.Channel, m.Thread != "", true) {
				continue
			}
			return place{group: c.Group, channel: m.Channel, thread: m.Thread}, true, true
		}
	}
	return place{}, found, false
}

// offerFromEvent turns a message of a group's log that carries a file into an incoming transfer waiting for
// the user: the card the members see, also those who were offline when it was posted. The same rule as for
// an offer applies; a message that does not pass it makes nothing.
func (a *App) offerFromEvent(c convlog.Conv, m convlog.Message) {
	if a.cfg.FileNet == nil || c.Kind != KindGroup || m.Mine || m.Deleted || m.File == nil || m.File.Root == "" {
		return
	}
	node, ok := a.NodeOfPeer(m.Author)
	if !ok {
		return
	}
	from, ok := nodeOfHex(node)
	if !ok {
		return
	}
	fid, err1 := hex.DecodeString(m.File.ID)
	root, err2 := hex.DecodeString(m.File.Root)
	if err1 != nil || err2 != nil || len(fid) != 16 || len(root) != 32 || m.File.Size <= 0 {
		return
	}
	o := files.Offer{Size: uint64(m.File.Size), ChunkSize: files.ChunkSize, Name: m.File.Name, Mime: m.File.Mime, Sender: from}
	copy(o.FID[:], fid)
	copy(o.Root[:], root)
	if o.Validate() != nil {
		return
	}
	pub, err := a.cfg.PubOf(context.Background(), from)
	if err != nil || convsync.NodeOf(pub) != from {
		return
	}
	peer := types.PeerPubKeyToID(pub)
	l := a.cfg.Convs.Log()
	if hex.EncodeToString(peer[:]) != m.Author || !l.Participant(c, peer) || !l.MayPost(c, peer, m.Channel, m.Thread != "", true) {
		return
	}
	_, _ = a.addIncomingIn(from, place{group: c.Group, channel: m.Channel, thread: m.Thread}, o, nil)
}
