package app_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/voice"
	"github.com/echofog/echofog-core/internal/v2/voice/voicetest"
)

// The answer to a message request by a file, a voice message or an album is accepted as an answer by text is: it makes
// the one who wrote a contact, and only that one, within the limit of contacts.

// filesPair is newChatPair whose nodes can send files; limit, when above zero, is the number of contacts they may have.
func filesPair(t *testing.T, limit int) (shares func(node [32]byte) int) {
	t.Helper()
	holders := map[[32]byte]*holder{}
	chatPairConfig = func(c *app.Config) {
		h := &holder{}
		holders[c.Self] = h
		c.Files, c.FileNet, c.FileDir, c.MaxContacts = h, &fakeFiles{w: newWorld(), self: c.Self}, t.TempDir(), limit
	}
	t.Cleanup(func() { chatPairConfig = nil })
	// shares is how many files the node of this id has offered
	return func(node [32]byte) int {
		h := holders[node]
		h.mu.Lock()
		defer h.mu.Unlock()
		return len(h.added)
	}
}

// replies are the ways to answer with something that is no text.
var replies = map[string]func(t *testing.T, n *chatNode, to string) error{
	"voice message": func(t *testing.T, n *chatNode, to string) error {
		_, err := n.app.SendVoice(context.Background(), to, recording(3))
		return err
	},
	"file": func(t *testing.T, n *chatNode, to string) error {
		p := filepath.Join(t.TempDir(), "отчёт.pdf")
		if err := os.WriteFile(p, []byte("the report"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := n.app.SendFile(context.Background(), to, p)
		return err
	},
	"voice note": func(t *testing.T, n *chatNode, to string) error {
		_, err := n.app.SendVoiceNote(context.Background(), dm(to), voicetest.Clip(2), []byte{10, 40, 90}, "", "")
		return err
	},
	"album": func(t *testing.T, n *chatNode, to string) error {
		dir := t.TempDir()
		var ps []string
		for _, name := range []string{"a.jpg", "b.jpg"} {
			p := filepath.Join(dir, name)
			if err := os.WriteFile(p, append([]byte{0xff, 0xd8, 0xff}, make([]byte, 64)...), 0o600); err != nil {
				t.Fatal(err)
			}
			ps = append(ps, p)
		}
		_, err := n.app.SendAlbum(context.Background(), to, ps, "")
		return err
	},
}

// answer sends the reply and gives the open source files back afterwards: Windows cannot delete a file that is open.
func answer(t *testing.T, reply func(*testing.T, *chatNode, string) error, n *chatNode, to string) error {
	t.Helper()
	err := reply(t, n, to)
	t.Cleanup(func() {
		ts, _ := n.app.ListFileTransfers("")
		for _, tr := range ts {
			_ = n.app.CancelFile(tr.ID)
		}
	})
	return err
}

func contactsOf(t *testing.T, n *chatNode) []string {
	t.Helper()
	cs, err := n.app.Contacts()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range cs {
		out = append(out, c.Node)
	}
	return out
}

func TestAReplyByFileOrVoiceAnswersTheRequest(t *testing.T) {
	for name, reply := range replies {
		t.Run(name, func(t *testing.T) {
			filesPair(t, 0)
			_, a, b := strangerWrites(t)
			if err := answer(t, reply, b, a.nodeHex()); err != nil {
				t.Fatalf("the answer: %v", err)
			}
			if cs := contactsOf(t, b); len(cs) != 1 || cs[0] != a.nodeHex() {
				t.Fatalf("contacts %v", cs)
			}
			if reqs, _ := b.app.Requests(); len(reqs) != 0 {
				t.Fatalf("still a request: %+v", reqs)
			}
		})
	}
}

// Nobody who did not write is answered: no request, no contact.
func TestAFileOrVoiceToWhoDidNotWriteIsNoAnswer(t *testing.T) {
	for name, reply := range replies {
		t.Run(name, func(t *testing.T) {
			filesPair(t, 0)
			_, a, b := newChatPair(t)
			if err := answer(t, reply, b, a.nodeHex()); !errors.Is(err, app.ErrNoContact) {
				t.Fatalf("%v, want no contact", err)
			}
			if cs := contactsOf(t, b); len(cs) != 0 {
				t.Fatalf("contacts %v", cs)
			}
		})
	}
}

func TestAFileOrVoiceToABlockedStrangerIsRefused(t *testing.T) {
	for name, reply := range replies {
		t.Run(name, func(t *testing.T) {
			filesPair(t, 0)
			_, a, b := strangerWrites(t)
			if err := b.app.Block(a.nodeHex()); err != nil {
				t.Fatal(err)
			}
			// whichever way it is refused: blocked, or unknown
			if err := answer(t, reply, b, a.nodeHex()); err == nil || errors.Is(err, app.ErrTooManyContacts) {
				t.Fatalf("%v, want a refusal", err)
			}
			if cs := contactsOf(t, b); len(cs) != 0 {
				t.Fatalf("contacts %v", cs)
			}
		})
	}
}

// The limit of contacts holds for an answer too: the request stays, nobody is added.
func TestAFileOrVoiceReplyKeepsTheLimitOfContacts(t *testing.T) {
	for name, reply := range replies {
		t.Run(name, func(t *testing.T) {
			shares := filesPair(t, 1)
			_, a, b := strangerWrites(t)
			other := b.befriend(t, &chatNode{node: nid(5)})
			if err := answer(t, reply, b, a.nodeHex()); !errors.Is(err, app.ErrTooManyContacts) {
				t.Fatalf("%v, want too many contacts", err)
			}
			// what was refused was not offered to the stranger first
			if n := shares(b.node); n != 0 {
				t.Fatalf("%d files offered", n)
			}
			if cs := contactsOf(t, b); len(cs) != 1 || cs[0] != other {
				t.Fatalf("contacts %v", cs)
			}
			if reqs, _ := b.app.Requests(); len(reqs) != 1 {
				t.Fatalf("requests %+v", reqs)
			}
		})
	}
}

// What cannot be sent does not answer the request: the attachment is checked first, and only then the one who wrote becomes
// a contact.
func TestABadAttachmentDoesNotAnswerTheRequest(t *testing.T) {
	bad := map[string]func(t *testing.T, n *chatNode, to string) error{
		"file": func(t *testing.T, n *chatNode, to string) error {
			_, err := n.app.SendFile(context.Background(), to, filepath.Join(t.TempDir(), "nope.pdf"))
			return err
		},
		"album": func(t *testing.T, n *chatNode, to string) error {
			dir := t.TempDir()
			_, err := n.app.SendAlbum(context.Background(), to, []string{filepath.Join(dir, "a.jpg"), filepath.Join(dir, "b.jpg")}, "")
			return err
		},
		"voice message": func(t *testing.T, n *chatNode, to string) error {
			_, err := n.app.SendVoice(context.Background(), to, voice.Recording{Ogg: []byte("not an ogg")})
			return err
		},
	}
	for name, reply := range bad {
		t.Run(name, func(t *testing.T) {
			filesPair(t, 0)
			_, a, b := strangerWrites(t)
			if err := answer(t, reply, b, a.nodeHex()); err == nil || errors.Is(err, app.ErrNoContact) {
				t.Fatalf("%v, want the fault of the attachment", err)
			}
			if cs := contactsOf(t, b); len(cs) != 0 {
				t.Fatalf("contacts %v", cs)
			}
			if reqs, _ := b.app.Requests(); len(reqs) != 1 {
				t.Fatalf("requests %+v", reqs)
			}
		})
	}
}

// A file passed on to who wrote a message request answers it as any answer does: not past the limit of contacts, and
// not after the offer.
func TestAForwardToWhoWroteAMessageRequestKeepsTheLimitOfContacts(t *testing.T) {
	groupWorldConfig = func(c *app.Config) { c.MaxContacts = 1 }
	t.Cleanup(func() { groupWorldConfig = nil })
	w, ns, g1 := team(t, 3)
	alice, bob, carol := ns[0], ns[1], ns[2]
	ctx := context.Background()
	path, _ := writeTemp(t, 700)
	tr, err := alice.app.SendGroupFile(ctx, g1, "", "", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.app.CancelFile(tr.ID) })
	w.drain()
	accepted(t, bob, tr.ID)
	src := lastSaid(t, bob, gref(g1, ""), "план.bin")
	carol.befriend(t, bob)
	if _, err := carol.app.ChatSend(ctx, app.ChatRef{Kind: "dm", ID: bob.nodeHex()}, app.SendReq{Text: "привет"}); err != nil {
		t.Fatal(err)
	}
	w.drain()
	bob.befriend(t, alice) // the limit is reached
	bob.hold.mu.Lock()
	before := len(bob.hold.added)
	bob.hold.mu.Unlock()
	if _, err := bob.app.ChatForward(ctx, gref(g1, ""), src.ID, app.ChatRef{Kind: "dm", ID: carol.nodeHex()}); !errors.Is(err, app.ErrTooManyContacts) {
		t.Fatalf("%v, want too many contacts", err)
	}
	bob.hold.mu.Lock()
	after := len(bob.hold.added)
	bob.hold.mu.Unlock()
	if after != before {
		t.Fatalf("%d files offered to the stranger", after-before)
	}
}
