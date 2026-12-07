package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/voice"
)

// A voice note (E29-VOICE-1) is an ordinary chat message, so history, replies, reactions, deletion and unread counts
// work as for any other: its metadata holds {"voice":{"dur","wave"}} and its clip travels as a file (files/2). In a
// group the file is the attachment of the message. A direct chat takes no attachment, so there the clip is offered as
// a file beside the message and the metadata names it ("fid"). An app that does not know the tag shows the neutral
// text and the file. Nothing new goes on the wire.
//
// This node keeps, apart from the log: which sender's file a message names (vn/w), so that a direct offer that comes
// before or after its message is taken without asking, and which file a message had (vn/m), because a deleted message
// says nothing any more.

var (
	ErrVoiceFetching = errors.New("the voice message is still being downloaded")
	ErrVoiceGone     = errors.New("the voice message is not on this device")
	ErrVoiceFailed   = errors.New("the voice message could not be downloaded")
)

const (
	noteWanted  = "vn/w/" // + file id + "/" + sender node: noteLive or noteDeleted
	noteMessage = "vn/m/" // + conversation + "/" + message id
	noteOutDir  = "voice-out"
	// noteLevels bounds the loudness the recorder gives: one level per 20 ms of five minutes
	noteLevels = voice.MaxDurationMS / 20

	noteLive    = byte(1)
	noteDeleted = byte(2)
)

type noteTag struct {
	Fid  string `json:"fid,omitempty"`
	Dur  uint32 `json:"dur"`
	Wave []int  `json:"wave"`
}

// noteRef says whose clip a message names and in which chat.
type noteRef struct {
	Fid    string `json:"f"`
	Sender string `json:"s"`
	Peer   string `json:"p,omitempty"` // a direct chat: the other side
	Group  string `json:"g,omitempty"`
}

func tagIn(metadata string) (noteTag, bool) {
	if !strings.Contains(metadata, `"voice"`) {
		return noteTag{}, false
	}
	var v struct {
		Voice *noteTag `json:"voice"`
	}
	if json.Unmarshal([]byte(metadata), &v) != nil || v.Voice == nil || v.Voice.Dur == 0 || v.Voice.Dur > voice.MaxDurationMS {
		return noteTag{}, false
	}
	return *v.Voice, true
}

// noteOf reads a message of the chat ref as a voice note.
func (a *App) noteOf(ref ChatRef, m convlog.Message) (noteRef, bool) {
	tag, ok := tagIn(m.Metadata)
	if !ok || m.Deleted {
		return noteRef{}, false
	}
	r := noteRef{Sender: hex.EncodeToString(a.cfg.Self[:])}
	if !m.Mine {
		if r.Sender, ok = a.NodeOfPeer(m.Author); !ok {
			return noteRef{}, false
		}
	}
	switch ref.Kind {
	case KindDM:
		r.Peer, r.Fid = ref.ID, tag.Fid
	case KindGroup:
		if m.File == nil || m.File.Name != voice.FileName || m.File.Mime != voice.MIME {
			return noteRef{}, false
		}
		r.Group, r.Fid = ref.ID, m.File.ID
	}
	if raw, err := hex.DecodeString(r.Fid); err != nil || len(raw) != 16 {
		return noteRef{}, false
	}
	return r, true
}

// fits reports whether the transfer is the clip r speaks of: a small Ogg file of that sender, in that chat. Whoever
// writes a message chooses the ID it names, so nothing else is ever taken or removed by it.
func (a *App) fits(x *xfer, r noteRef) bool {
	self := hex.EncodeToString(a.cfg.Self[:])
	if x.rec.Voice || x.rec.Name != voice.FileName || x.rec.Mime != voice.MIME || x.rec.Size > voice.MaxAudioBytes ||
		hex.EncodeToString(x.offer.Sender[:]) != r.Sender || x.rec.Group != r.Group {
		return false
	}
	switch {
	case r.Group != "":
		return true
	case x.rec.Dir == DirOut:
		return r.Sender == self && x.rec.Peer == r.Peer
	}
	return r.Sender == r.Peer
}

// markNote flags the transfer as the clip of a voice note; it reports whether it is one.
func (a *App) markNote(r noteRef) bool {
	s := &a.fx
	s.mu.Lock()
	x, err := a.get(r.Fid)
	if err != nil || !a.fits(x, r) {
		s.mu.Unlock()
		return false
	}
	if x.rec.Note {
		s.mu.Unlock()
		return true
	}
	x.rec.Note = true
	a.save(x)
	t := snap(x)
	s.mu.Unlock()
	a.emit(t)
	return true
}

// takeNote fetches the clip of a voice note of a direct chat without asking: the sender is a contact that is not
// blocked (a stranger's message request brings no file at all). A group's clip waits until it is played, and so does
// every clip while the automatic download of voice messages is off.
func (a *App) takeNote(r noteRef) {
	if !a.markNote(r) || r.Group != "" || r.Sender != r.Peer || !a.VoiceAutoDownload() {
		return
	}
	from, ok := nodeOfHex(r.Sender)
	if !ok || a.contactOK(from) != nil {
		return
	}
	a.fx.mu.Lock()
	x, err := a.get(r.Fid)
	offered := err == nil && x.rec.Dir == DirIn && x.rec.State == FileOffered
	a.fx.mu.Unlock()
	if offered {
		_, _ = a.AcceptFile(r.Fid)
	}
}

// noteOffered is called for a new offer: a message that came first may name it.
func (a *App) noteOffered(x *xfer) {
	a.fx.mu.Lock()
	fid, sender, group := x.rec.ID, hex.EncodeToString(x.offer.Sender[:]), x.rec.Group
	a.fx.mu.Unlock()
	v, err := a.cfg.Store.Get([]byte(noteWanted + fid + "/" + sender))
	if err != nil || len(v) != 1 {
		return
	}
	r := noteRef{Fid: fid, Sender: sender, Group: group}
	if group == "" {
		r.Peer = sender
	}
	if v[0] == noteDeleted {
		a.eraseNote(r) // the offer limped in after its message was deleted
		return
	}
	a.takeNote(r)
}

// onVoiceNotes runs for every change of a log: a new voice note is remembered and its clip taken, a deleted one takes
// its clip with it.
func (a *App) onVoiceNotes(ch convlog.Change) {
	ref, ok := a.refOf(ch.Conv)
	if !ok {
		return
	}
	for _, m := range ch.Messages {
		key := []byte(noteMessage + ref.ID + "/" + m.ID)
		if m.Deleted {
			raw, err := a.cfg.Store.Get(key)
			var r noteRef
			if err != nil || json.Unmarshal(raw, &r) != nil {
				continue
			}
			_ = a.cfg.Store.Delete(key)
			_ = a.cfg.Store.Put([]byte(noteWanted+r.Fid+"/"+r.Sender), []byte{noteDeleted})
			// apart: stopping a download waits for it, and this runs on the goroutine that took the event in
			go a.eraseNote(r)
			continue
		}
		r, ok := a.noteOf(ref, m)
		if !ok {
			continue
		}
		if _, err := a.cfg.Store.Get(key); err == nil {
			continue // seen before: a clip cleared since is not fetched again
		}
		a.rememberNote(key, r)
		a.takeNote(r)
	}
}

func (a *App) rememberNote(key []byte, r noteRef) {
	raw, _ := json.Marshal(r)
	_ = a.cfg.Store.Put(key, raw)
	_ = a.cfg.Store.Put([]byte(noteWanted+r.Fid+"/"+r.Sender), []byte{noteLive})
}

// eraseNote removes this device's clip of a deleted voice note: an offer is withdrawn or a download stopped, the file
// and its parts go.
func (a *App) eraseNote(r noteRef) {
	s := &a.fx
	s.mu.Lock()
	x, err := a.get(r.Fid)
	if err != nil || !a.fits(x, r) {
		s.mu.Unlock()
		return
	}
	open := !final(x.rec.State)
	s.mu.Unlock()
	if open {
		_ = a.CancelFile(r.Fid)
	}
	a.release(x)
	s.mu.Lock()
	path, dir := x.rec.Path, x.rec.Dir
	x.rec.Path, x.rec.Cleared, x.rec.Note = "", true, true
	a.save(x)
	t := snap(x)
	s.mu.Unlock()
	if path != "" && a.underFileDir(path) {
		_ = os.Remove(path)
		if dir == DirOut {
			_ = os.Remove(filepath.Dir(path)) // the clip's own directory, empty now
		}
	}
	if dir == DirIn {
		a.dropPartial(x.offer)
	}
	a.emit(t)
}

func (a *App) underFileDir(path string) bool {
	rel, err := filepath.Rel(a.cfg.FileDir, path)
	return err == nil && filepath.IsLocal(rel)
}

func noteText(ms uint32) string {
	s := ms / 1000
	return fmt.Sprintf("Голосовое сообщение, %d:%02d", s/60, s%60)
}

// SendVoiceNote sends the Ogg Opus clip as a voice message of the chat; levels is the loudness of every 20 ms, for the
// waveform. The clip is cleaned of what names the recorder before it is stored or sent.
func (a *App) SendVoiceNote(ctx context.Context, ref ChatRef, ogg, levels []byte, replyTo, thread string) (convlog.Message, error) {
	var none convlog.Message
	if a.cfg.Files == nil || a.cfg.Chat == nil || a.cfg.FileDir == "" {
		return none, ErrFilesOff
	}
	clean, ms, err := voice.Sanitize(ogg)
	if err != nil {
		return none, err
	}
	if ms > voice.MaxDurationMS {
		return none, voice.ErrTooLong
	}
	if ref.Kind == KindDM {
		// one who wrote a message request is answered after the clip is made (takeReply), not before
		if _, err := a.contactNode(ref.ID); err != nil {
			return none, err
		}
	} else if _, err := a.resolve(ctx, ref, true); err != nil {
		return none, err
	}
	reply, err := parseEvent(replyTo)
	if err != nil {
		return none, err
	}
	tag := noteTag{Dur: ms}
	for _, v := range voice.Waveform(levels[:min(len(levels), noteLevels)], voice.WavePoints) {
		tag.Wave = append(tag.Wave, int(v))
	}
	metadata := func() string {
		raw, _ := json.Marshal(map[string]noteTag{"voice": tag})
		return string(raw)
	}
	var name [16]byte
	if _, err := rand.Read(name[:]); err != nil {
		return none, err
	}
	dir := filepath.Join(a.cfg.FileDir, noteOutDir, hex.EncodeToString(name[:]))
	path := filepath.Join(dir, voice.FileName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return none, err
	}
	drop := func() { _ = os.Remove(path); _ = os.Remove(dir) }
	if err := os.WriteFile(path, clean, 0o600); err != nil {
		drop()
		return none, err
	}
	if ref.Kind == KindGroup {
		t, id, err := a.sendAttachment(ctx, ref.ID, ref.Channel, thread, path,
			attOpts{text: noteText(ms), metadata: metadata(), mime: voice.MIME, reply: reply})
		if err != nil {
			drop()
			return none, err
		}
		r := noteRef{Fid: t.ID, Sender: hex.EncodeToString(a.cfg.Self[:]), Group: ref.ID}
		a.rememberNote([]byte(noteMessage+ref.ID+"/"+id.String()), r)
		a.markNote(r)
		return a.ChatMessage(ctx, ref, id.String())
	}
	peer, err := a.contactNode(ref.ID)
	if err != nil {
		drop()
		return none, err
	}
	a.sweep()
	sh, src, err := a.prepare(path, voice.MIME, [][32]byte{peer})
	if err != nil {
		drop()
		return none, err
	}
	if err := a.takeReply(peer, ref.ID); err != nil {
		_ = src.Close()
		drop()
		return none, err
	}
	// the offer first: an offer that cannot be made leaves no message without a clip
	t, err := a.publish(ctx, sh, src, path, strings.ToLower(ref.ID), "", false, sh.Offer.Message())
	if err != nil {
		drop()
		return none, err
	}
	tag.Fid = t.ID
	r := noteRef{Fid: t.ID, Sender: hex.EncodeToString(a.cfg.Self[:]), Peer: ref.ID}
	a.markNote(r)
	m, err := a.ChatSend(ctx, ref, SendReq{Text: noteText(ms), Metadata: metadata(), ReplyTo: replyTo, Thread: thread})
	if m.ID == "" {
		_ = a.CancelFile(t.ID)
		drop()
		return none, err
	}
	a.rememberNote([]byte(noteMessage+ref.ID+"/"+m.ID), r)
	return m, err
}

// VoiceClip is the clean clip of a voice note of the chat. A clip not yet fetched is asked for and ErrVoiceFetching
// returned: the transfer says when it is there. A download that failed returns ErrVoiceFailed; the call after that one
// tries again.
func (a *App) VoiceClip(ctx context.Context, ref ChatRef, msgID string) ([]byte, error) {
	m, err := a.ChatMessage(ctx, ref, msgID)
	if err != nil {
		return nil, err
	}
	r, ok := a.noteOf(ref, m)
	if !ok {
		return nil, ErrVoiceGone
	}
	s := &a.fx
	s.mu.Lock()
	x, err := a.get(r.Fid)
	if err != nil || !a.fits(x, r) || x.rec.Cleared {
		s.mu.Unlock()
		return nil, ErrVoiceGone
	}
	dir, state, path := x.rec.Dir, x.rec.State, x.rec.Path
	if dir == DirIn && state == FileFailed {
		if x.running { // its fetch is still winding down
			s.mu.Unlock()
			return nil, ErrVoiceFetching
		}
		// said once: the clip goes back on offer, and asking again fetches it
		x.rec.State, x.rec.Error = FileOffered, ""
		a.save(x)
		t := snap(x)
		s.mu.Unlock()
		a.emit(t)
		return nil, ErrVoiceFailed
	}
	if state == FileDone {
		a.touchLocked(x)
	}
	s.mu.Unlock()
	if dir == DirIn {
		switch state {
		case FileDone:
		case FileOffered:
			if _, err := a.AcceptFile(r.Fid); err != nil && !errors.Is(err, ErrBadState) {
				return nil, err
			}
			return nil, ErrVoiceFetching
		case FileActive:
			return nil, ErrVoiceFetching
		default:
			return nil, ErrVoiceGone
		}
	}
	if path == "" {
		return nil, ErrVoiceGone
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, ErrVoiceGone
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, voice.MaxAudioBytes+1))
	if err != nil {
		return nil, ErrVoiceGone
	}
	// what came from another is checked and cleaned again before it is played
	clean, _, err := voice.Sanitize(raw)
	return clean, err
}
