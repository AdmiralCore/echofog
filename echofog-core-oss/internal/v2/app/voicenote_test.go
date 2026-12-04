package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/files"
	"github.com/echofog/echofog-core/internal/v2/voice"
)

// ---- E29-VOICE-1: a voice message is a chat message with its clip as a file -----------------------------------------

// voiceFriends makes two nodes that are contacts of each other, with an open direct chat.
func voiceFriends(t *testing.T) (*gWorld, *gNode, *gNode) {
	t.Helper()
	w, ns := newGroupWorld(t, 2)
	ns[0].befriend(t, ns[1])
	ns[1].befriend(t, ns[0])
	w.drain()
	return w, ns[0], ns[1]
}

func sendNote(t *testing.T, from *gNode, ref app.ChatRef) convlog.Message {
	t.Helper()
	rec := recording(5)
	m, err := from.app.SendVoiceNote(context.Background(), ref, rec.Ogg, rec.Levels, "", "")
	if err != nil {
		t.Fatalf("SendVoiceNote: %v", err)
	}
	// a clip still offered holds its file open: Windows would not remove the test's directory
	t.Cleanup(func() {
		for _, tr := range notes(from) {
			_ = from.app.CancelFile(tr.ID)
		}
	})
	return m
}

type noteTag struct {
	Voice *struct {
		Fid  string `json:"fid"`
		Dur  int    `json:"dur"`
		Wave []int  `json:"wave"`
	} `json:"voice"`
}

func tagOf(t *testing.T, metadata string) noteTag {
	t.Helper()
	var n noteTag
	if err := json.Unmarshal([]byte(metadata), &n); err != nil || n.Voice == nil {
		t.Fatalf("metadata %q: %v", metadata, err)
	}
	if n.Voice.Dur <= 0 || len(n.Voice.Wave) != voice.WavePoints {
		t.Fatalf("tag %+v", n.Voice)
	}
	return n
}

func noteIn(t *testing.T, n *gNode, ref app.ChatRef) (convlog.Message, bool) {
	t.Helper()
	page, err := n.app.ChatHistory(context.Background(), ref, "", 50)
	if err != nil {
		t.Fatalf("ChatHistory: %v", err)
	}
	for _, m := range page.Messages {
		if strings.Contains(m.Metadata, `"voice"`) && !m.Deleted {
			return m, true
		}
	}
	return convlog.Message{}, false
}

func plays(t *testing.T, n *gNode, ref app.ChatRef, id string) []byte {
	t.Helper()
	var clip []byte
	until(t, "the clip to play", func() bool {
		var err error
		clip, err = n.app.VoiceClip(context.Background(), ref, id)
		return err == nil
	})
	if _, _, err := voice.Sanitize(clip); err != nil || bytes.Contains(clip, []byte("libopus")) {
		t.Fatalf("the clip is not clean: %v", err)
	}
	return clip
}

func notes(n *gNode) []app.Transfer {
	l, _ := n.app.ListFileTransfers("")
	return l
}

func TestAVoiceNoteInADirectChatArrivesByItselfPlaysAndDiesWithItsMessage(t *testing.T) {
	w, alice, bob := voiceFriends(t)
	ctx := context.Background()
	sent := sendNote(t, alice, dm(bob.nodeHex()))
	if sent.Text != "Голосовое сообщение, 0:05" && sent.Text != "Голосовое сообщение, 0:04" {
		t.Fatalf("the text for older apps: %q", sent.Text)
	}
	fid := tagOf(t, sent.Metadata).Voice.Fid
	w.drain()
	got, ok := noteIn(t, bob, dm(alice.nodeHex()))
	if !ok || tagOf(t, got.Metadata).Voice.Fid != fid {
		t.Fatalf("the message did not arrive: %v %+v", ok, got)
	}
	// nobody accepted anything
	until(t, "the clip to come by itself", func() bool { tr, err := bob.app.GetFileTransfer(fid); return err == nil && tr.State == app.FileDone })
	tr, _ := bob.app.GetFileTransfer(fid)
	if !tr.VoiceNote || tr.Voice {
		t.Fatalf("transfer %+v", tr)
	}
	plays(t, bob, dm(alice.nodeHex()), got.ID)
	plays(t, alice, dm(bob.nodeHex()), sent.ID)
	mine, err := alice.app.GetFileTransfer(fid)
	if err != nil || !mine.VoiceNote || !exists(mine.Path) || !exists(tr.Path) {
		t.Fatalf("both keep the clip: %+v %+v %v", mine, tr, err)
	}

	if err := alice.app.ChatDelete(ctx, dm(bob.nodeHex()), sent.ID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	until(t, "both copies to go", func() bool { return !exists(mine.Path) && !exists(tr.Path) })
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob} {
		ref, id := dm(bob.nodeHex()), sent.ID
		if n == bob {
			ref, id = dm(alice.nodeHex()), got.ID
		}
		if _, err := n.app.VoiceClip(ctx, ref, id); err == nil {
			t.Errorf("%s still plays a deleted voice message", name)
		}
	}
}

// the offer and the message travel by two ways: either may come first
func TestTheOfferThatComesAfterItsMessageIsTakenToo(t *testing.T) {
	w, alice, bob := voiceFriends(t)
	var offer *chatpb.PersonalMessageProto
	w.drop = func(l gLetter) bool {
		if l.pm.GetType() == chatpb.PersonalMessageType_MSG_TYPE_FILE {
			offer = l.pm
			return true
		}
		return false
	}
	fid := tagOf(t, sendNote(t, alice, dm(bob.nodeHex())).Metadata).Voice.Fid
	w.drain()
	if _, ok := noteIn(t, bob, dm(alice.nodeHex())); !ok || offer == nil {
		t.Fatal("the message did not come, or nothing was offered")
	}
	bob.app.OnIncoming(context.Background(), alice.node, offer)
	until(t, "the clip", func() bool { tr, err := bob.app.GetFileTransfer(fid); return err == nil && tr.State == app.FileDone })
}

func TestDeletingAVoiceNoteNotYetDownloadedCancelsIt(t *testing.T) {
	w, alice, bob := voiceFriends(t)
	var offer *chatpb.PersonalMessageProto
	w.drop = func(l gLetter) bool {
		if l.pm.GetType() == chatpb.PersonalMessageType_MSG_TYPE_FILE {
			offer = l.pm
			return true
		}
		return false
	}
	sent := sendNote(t, alice, dm(bob.nodeHex()))
	fid := tagOf(t, sent.Metadata).Voice.Fid
	w.drain()
	if err := alice.app.ChatDelete(context.Background(), dm(bob.nodeHex()), sent.ID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	bob.app.OnIncoming(context.Background(), alice.node, offer) // the offer limps in after the delete
	until(t, "the late offer to be refused", func() bool {
		tr, err := bob.app.GetFileTransfer(fid)
		if err == nil && (tr.State == app.FileActive || tr.State == app.FileDone) {
			t.Fatalf("the clip of a deleted message was fetched: %+v", tr)
		}
		return err == nil && tr.State == app.FileCancelled && tr.VoiceNote
	})
	until(t, "the sender to stop offering", func() bool {
		tr, err := alice.app.GetFileTransfer(fid)
		return err == nil && (tr.State == app.FileCancelled || tr.Cleared)
	})
}

func TestAVoiceNoteIsNotFetchedFromABlockedPersonOrAStranger(t *testing.T) {
	for _, how := range []string{"blocked", "stranger"} {
		t.Run(how, func(t *testing.T) {
			w, ns := newGroupWorld(t, 2)
			alice, bob := ns[0], ns[1]
			alice.befriend(t, bob)
			if how == "blocked" {
				bob.befriend(t, alice)
				w.drain()
				if err := bob.app.Block(alice.nodeHex()); err != nil {
					t.Fatal(err)
				}
			}
			w.drain()
			fid := tagOf(t, sendNote(t, alice, dm(bob.nodeHex())).Metadata).Voice.Fid
			w.drain()
			if tr, err := bob.app.GetFileTransfer(fid); err == nil {
				t.Fatalf("a transfer appeared: %+v", tr)
			}
		})
	}
}

// only an offer that a voice message of its sender names, and that looks like a clip, comes by itself
func TestOtherOffersStillWaitAndNobodyErasesWhatIsNotTheirs(t *testing.T) {
	w, alice, bob := voiceFriends(t)
	ctx := context.Background()
	path, _ := writeTemp(t, 1500)
	plain, err := alice.app.SendFile(ctx, bob.nodeHex(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.app.CancelFile(plain.ID) })
	meta := `{"voice":{"fid":"` + plain.ID + `","dur":1000,"wave":[1]}}`
	for _, who := range []*gNode{alice, bob} { // the sender and the other side both name a file that is no clip
		other := alice
		if who == alice {
			other = bob
		}
		m, err := who.app.ChatSend(ctx, dm(other.nodeHex()), app.SendReq{Text: "x", Metadata: meta})
		if err != nil {
			t.Fatal(err)
		}
		w.drain()
		if err := who.app.ChatDelete(ctx, dm(other.nodeHex()), m.ID); err != nil {
			t.Fatal(err)
		}
		w.drain()
	}
	for name, n := range map[string]*gNode{"alice": alice, "bob": bob} {
		tr, err := n.app.GetFileTransfer(plain.ID)
		if err != nil || tr.State != app.FileOffered || tr.Cleared {
			t.Errorf("%s: the ordinary file was touched: %+v %v", name, tr, err)
		}
	}
	if !exists(path) {
		t.Error("the sender's own file was removed")
	}
	// a real clip of alice that bob names in a message of bob's own stays
	sent := sendNote(t, alice, dm(bob.nodeHex()))
	fid := tagOf(t, sent.Metadata).Voice.Fid
	w.drain()
	m, err := bob.app.ChatSend(ctx, dm(alice.nodeHex()), app.SendReq{Text: "x", Metadata: `{"voice":{"fid":"` + fid + `","dur":1000,"wave":[1]}}`})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := bob.app.ChatDelete(ctx, dm(alice.nodeHex()), m.ID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	plays(t, alice, dm(bob.nodeHex()), sent.ID)
	until(t, "the other side to have it too", func() bool { tr, err := bob.app.GetFileTransfer(fid); return err == nil && tr.State == app.FileDone })
}

func TestAVoiceNoteInAGroupIsAnAttachmentWithItsTag(t *testing.T) {
	w, ns, g := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	sent := sendNote(t, alice, gref(g, ""))
	if sent.File == nil || sent.File.Name != "voice.ogg" || sent.File.Mime != "audio/ogg" || !strings.HasPrefix(sent.Text, "Голосовое сообщение, 0:0") {
		t.Fatalf("message %+v %+v", sent, sent.File)
	}
	tagOf(t, sent.Metadata)
	w.drain()
	got, ok := noteIn(t, bob, gref(g, ""))
	if !ok || got.File == nil {
		t.Fatal("the message did not arrive")
	}
	tagOf(t, got.Metadata)
	// in a group nothing comes until it is played
	tr, err := bob.app.GetFileTransfer(got.File.ID)
	if err != nil || tr.State != app.FileOffered || !tr.VoiceNote {
		t.Fatalf("before playing: %+v %v", tr, err)
	}
	if _, err := bob.app.VoiceClip(ctx, gref(g, ""), got.ID); !errors.Is(err, app.ErrVoiceFetching) {
		t.Fatalf("the first play: %v", err)
	}
	plays(t, bob, gref(g, ""), got.ID)
	plays(t, alice, gref(g, ""), sent.ID)
	mine, _ := alice.app.GetFileTransfer(got.File.ID)
	theirs, _ := bob.app.GetFileTransfer(got.File.ID)
	if err := alice.app.ChatDelete(ctx, gref(g, ""), sent.ID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	until(t, "both copies to go", func() bool { return !exists(mine.Path) && !exists(theirs.Path) })
}

func TestAVoiceNoteThatIsNotAClipIsNotSent(t *testing.T) {
	w, alice, bob := voiceFriends(t)
	_, err := alice.app.SendVoiceNote(context.Background(), dm(bob.nodeHex()), []byte("not ogg"), nil, "", "")
	if !errors.Is(err, voice.ErrOgg) {
		t.Fatalf("error %v", err)
	}
	w.drain()
	if w.fileOffers != 0 || len(notes(alice)) != 0 {
		t.Fatal("something was offered")
	}
	if es, _ := os.ReadDir(alice.fileDir); len(es) != 0 {
		t.Fatal("something was left on disk")
	}
}

// the sender of a clip is part of what makes it one: a third contact who names another's clip in a message of their own
// and deletes it erases nothing
func TestAThirdContactNamingAnothersClipErasesNothing(t *testing.T) {
	w, ns := newGroupWorld(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	for _, other := range []*gNode{alice, carol} {
		other.befriend(t, bob)
		bob.befriend(t, other)
	}
	w.drain()
	ctx := context.Background()
	fid := tagOf(t, sendNote(t, alice, dm(bob.nodeHex())).Metadata).Voice.Fid
	w.drain()
	until(t, "the clip", func() bool { tr, err := bob.app.GetFileTransfer(fid); return err == nil && tr.State == app.FileDone })
	got, ok := noteIn(t, bob, dm(alice.nodeHex()))
	if !ok {
		t.Fatal("the message did not arrive")
	}
	m, err := carol.app.ChatSend(ctx, dm(bob.nodeHex()), app.SendReq{Text: "x", Metadata: `{"voice":{"fid":"` + fid + `","dur":1000,"wave":[1]}}`})
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	if err := carol.app.ChatDelete(ctx, dm(bob.nodeHex()), m.ID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	tr, _ := bob.app.GetFileTransfer(fid)
	// the erase runs apart from the delete: give a wrong one the time to happen
	for end := time.Now().Add(300 * time.Millisecond); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		if !exists(tr.Path) {
			t.Fatal("the clip was erased by someone who did not send it")
		}
	}
	plays(t, bob, dm(alice.nodeHex()), got.ID)
}

// what comes by itself is small: a file past the size of a clip waits, whatever it is called and whoever names it
func TestAFileTooBigForAClipIsNotFetchedByItself(t *testing.T) {
	w, alice, bob := voiceFriends(t)
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "voice.ogg")
	if err := os.WriteFile(path, make([]byte, 3<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	// whoever offers a file writes its type: this one says it is audio/ogg
	w.drop = func(l gLetter) bool {
		if l.pm.GetType() == chatpb.PersonalMessageType_MSG_TYPE_FILE {
			o, err := files.OfferFrom(l.pm)
			if err != nil {
				t.Fatal(err)
			}
			o.Mime = voice.MIME
			l.pm.Metadata = o.Message().Metadata
		}
		return false
	}
	big, err := alice.app.SendFile(ctx, bob.nodeHex(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.app.CancelFile(big.ID) })
	w.drain()
	if _, err := alice.app.ChatSend(ctx, dm(bob.nodeHex()), app.SendReq{Text: "x", Metadata: `{"voice":{"fid":"` + big.ID + `","dur":1000,"wave":[1]}}`}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	tr, err := bob.app.GetFileTransfer(big.ID)
	if err != nil || tr.Name != "voice.ogg" || tr.Mime != "audio/ogg" {
		t.Fatalf("the file must look like a clip in all but its size: %+v %v", tr, err)
	}
	if tr.State != app.FileOffered || tr.VoiceNote {
		t.Fatalf("it was taken for a clip: %+v", tr)
	}
}

// whoever turned the setting of voice messages off gets nothing by itself, however much other files come: the clip
// comes when it is played
func TestWithVoiceDownloadOffAVoiceNoteWaitsUntilPlayed(t *testing.T) {
	w, alice, bob := voiceFriends(t)
	if err := bob.app.SetAutoDownload(1 << 30); err != nil {
		t.Fatal(err)
	}
	if err := bob.app.SetVoiceAutoDownload(false); err != nil {
		t.Fatal(err)
	}
	if bob.app.VoiceAutoDownload() {
		t.Fatal("the setting did not turn off")
	}
	ctx := context.Background()
	fid := tagOf(t, sendNote(t, alice, dm(bob.nodeHex())).Metadata).Voice.Fid
	w.drain()
	got, ok := noteIn(t, bob, dm(alice.nodeHex()))
	if !ok {
		t.Fatal("the message did not arrive")
	}
	tr, err := bob.app.GetFileTransfer(fid)
	if err != nil || tr.State != app.FileOffered || !tr.VoiceNote {
		t.Fatalf("before playing: %+v %v", tr, err)
	}
	if _, err := bob.app.VoiceClip(ctx, dm(alice.nodeHex()), got.ID); !errors.Is(err, app.ErrVoiceFetching) {
		t.Fatalf("the first play: %v", err)
	}
	until(t, "the clip", func() bool { tr, err := bob.app.GetFileTransfer(fid); return err == nil && tr.State == app.FileDone })
	plays(t, bob, dm(alice.nodeHex()), got.ID)
}

// a download that failed for good is said to have failed, and the next play asks for the clip again
func TestAVoiceNoteWhoseDownloadFailedSaysSoAndIsFetchedAgainWhenAsked(t *testing.T) {
	var cfgs []app.Config
	groupWorldConfig = func(c *app.Config) { cfgs = append(cfgs, *c) }
	t.Cleanup(func() { groupWorldConfig = nil })
	w, alice, bob := voiceFriends(t)
	net := cfgs[1].FileNet.(*fakeFiles)
	broken := func(err error) {
		net.mu.Lock()
		net.err = err
		net.mu.Unlock()
	}
	broken(errors.New("the disk is broken"))
	ctx := context.Background()
	fid := tagOf(t, sendNote(t, alice, dm(bob.nodeHex())).Metadata).Voice.Fid
	w.drain()
	got, ok := noteIn(t, bob, dm(alice.nodeHex()))
	if !ok {
		t.Fatal("the message did not arrive")
	}
	until(t, "the download to fail", func() bool { tr, err := bob.app.GetFileTransfer(fid); return err == nil && tr.State == app.FileFailed })
	var err error
	until(t, "the answer", func() bool {
		_, err = bob.app.VoiceClip(ctx, dm(alice.nodeHex()), got.ID)
		return !errors.Is(err, app.ErrVoiceFetching)
	})
	if !errors.Is(err, app.ErrVoiceFailed) {
		t.Fatalf("a failed download: %v", err)
	}
	broken(nil)
	if _, err := bob.app.VoiceClip(ctx, dm(alice.nodeHex()), got.ID); !errors.Is(err, app.ErrVoiceFetching) {
		t.Fatalf("asked again: %v", err)
	}
	until(t, "the clip", func() bool { tr, err := bob.app.GetFileTransfer(fid); return err == nil && tr.State == app.FileDone })
	plays(t, bob, dm(alice.nodeHex()), got.ID)
}

// voice messages have a setting of their own, on from the start: with pictures and video on "ask every time" a voice
// note of a direct chat still comes by itself
func TestByDefaultAVoiceNoteInADirectChatComesByItself(t *testing.T) {
	w, alice, bob := voiceFriends(t)
	if got := bob.app.AutoDownload(); got != 0 {
		t.Fatalf("pictures and video: %d by default", got)
	}
	if u, err := bob.app.StorageUsage(); err != nil || !u.VoiceAutoDownload || !bob.app.VoiceAutoDownload() {
		t.Fatalf("voice messages are not fetched by default: %+v %v", u, err)
	}
	fid := tagOf(t, sendNote(t, alice, dm(bob.nodeHex())).Metadata).Voice.Fid
	w.drain()
	until(t, "the clip to come by itself", func() bool { tr, err := bob.app.GetFileTransfer(fid); return err == nil && tr.State == app.FileDone })
	for _, on := range []bool{false, true} {
		if err := bob.app.SetVoiceAutoDownload(on); err != nil {
			t.Fatal(err)
		}
		if u, err := bob.app.StorageUsage(); err != nil || u.VoiceAutoDownload != on || bob.app.VoiceAutoDownload() != on {
			t.Fatalf("set to %v: %+v %v", on, u, err)
		}
	}
}
