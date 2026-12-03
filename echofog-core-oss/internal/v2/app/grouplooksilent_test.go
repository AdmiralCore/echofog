package app_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/echofog/echofog-core/internal/services/convlog"
	"github.com/echofog/echofog-core/internal/v2/app"
)

// The media of a look is a service message: a member's unread count and the last message of the chat stay as
// they were, and the file still reaches the member through the files of the group.
func TestGroupLookFileMessageCountsNowhere(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	send(t, ns[0], gref(id, ""), "настоящее сообщение")
	w.drain()
	state := func(n *gNode) (int, string) {
		st, err := n.app.GroupChannelStats(id)
		if err != nil {
			t.Fatal(err)
		}
		m := st[""]
		if m.Last == nil {
			t.Fatalf("no last message: %+v", m)
		}
		return m.Unread, m.Last.Text
	}
	u1, l1 := state(ns[1])
	if u1 != 1 || l1 != "настоящее сообщение" {
		t.Fatalf("the stand: %d %q", u1, l1)
	}
	settle(t, ns)
	data := pngBytes(5000)
	fid := lookWithFile(t, w, ns[0], id, data)
	for i := 1; i <= 2; i++ {
		if u, l := state(ns[i]); u != u1 || l != l1 {
			t.Errorf("member %d: unread %d, last %q after the media of the look", i, u, l)
		}
	}
	if _, err := ns[1].app.GetGroupLookFile(ctx, id, fid); err != nil {
		t.Fatal(err)
	}
	until(t, "the file to arrive", func() bool {
		b, err := ns[1].app.GetGroupLookFile(ctx, id, fid)
		return err == nil && bytes.Equal(b, data)
	})
	// the message is in the history with the mark, for a screen that hides it by the mark
	page, err := ns[1].app.ChatHistory(ctx, gref(id, ""), "", 50)
	if err != nil {
		t.Fatal(err)
	}
	marked := 0
	for _, m := range page.Messages {
		if m.Silent {
			marked++
		}
	}
	if marked != 1 {
		t.Errorf("%d messages carry the mark, want 1", marked)
	}
}

// A look that names the file of another member (a picture a member posted as an ordinary attachment) does not
// make that file the look's: the file of a look is the service message of the author of the look record.
func TestGroupLookFileOfAMemberIsNotTheLooksFile(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	settle(t, ns)
	path := filepath.Join(t.TempDir(), "своя.png")
	if err := os.WriteFile(path, pngBytes(3000), 0o600); err != nil {
		t.Fatal(err)
	}
	tr, err := ns[1].app.SendGroupFile(ctx, id, "", "", path)
	if err != nil {
		t.Fatal(err)
	}
	if err := ns[0].app.SetGroupLook(ctx, id, lookJSON, tr.ID); err != nil {
		t.Fatal(err)
	}
	w.drain()
	until(t, "the offer", func() bool { _, err := ns[2].app.AcceptFile(tr.ID); return err == nil })
	until(t, "the file to arrive", func() bool {
		x, _ := ns[2].app.GetFileTransfer(tr.ID)
		return x.State == app.FileDone
	})
	for i, n := range ns {
		if b, err := n.app.GetGroupLookFile(ctx, id, tr.ID); !errors.Is(err, app.ErrLookFile) || b != nil {
			t.Errorf("node %d: %d bytes, %v; a member's file must not be the look's", i, len(b), err)
		}
	}
}

// A member who posts attachments that name the look's file id (to be found first) takes nothing over: the
// others still get the owner's bytes.
func TestGroupLookFileCannotBeTakenOverByAMemberWithTheSameId(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	settle(t, ns)
	data := pngBytes(20000)
	fid := lookWithFile(t, w, ns[0], id, data)
	raw, _ := hex.DecodeString(fid)
	c := convlog.Group(id)
	for n := 1; n <= 60; n++ {
		root := bytes.Repeat([]byte{byte(n)}, 32)
		att := &convlog.Attachment{Fid: raw, Size: 12345, MerkleRoot: root, Name: "подмена.png", Mime: "image/png"}
		r, _, err := ns[1].eng.Log().AppendAttachment(c, "", att, att.Name, convlog.EventID{}, convlog.EventID{})
		if err != nil {
			t.Fatal(err)
		}
		if err := ns[1].eng.Publish(ctx, c, r); err != nil {
			t.Fatal(err)
		}
	}
	w.drain()
	var id16 [16]byte
	copy(id16[:], raw)
	if ref, ok := ns[2].eng.Log().AttachmentIn(c, id16); !ok || ref.Msg.Author == peerOf(ns[0]) {
		t.Skipf("the stand did not put the squatter first (found %v): nothing to prove", ok)
	}
	until(t, "the owner's file to arrive", func() bool {
		b, err := ns[2].app.GetGroupLookFile(ctx, id, fid)
		if err != nil {
			t.Fatalf("the look's file: %v", err)
		}
		return bytes.Equal(b, data)
	})
}

// A member whose message names the look's file id reaches a node before the owner's does: the transfer that node
// holds under that id is the member's offer (the first one under an id wins). It is not the look's file, and the
// node says so instead of waiting for it.
func TestGroupLookFileOfATransferMadeFromAMembersMessageIsRefused(t *testing.T) {
	w, ns, id := team(t, 3)
	ctx := context.Background()
	settle(t, ns)
	c := convlog.Group(id)
	w.drop = func(l gLetter) bool { return l.to == ns[2].node } // the third node hears nothing for now
	data := pngBytes(20000)
	fid := lookWithFile(t, w, ns[0], id, data)
	raw, _ := hex.DecodeString(fid)
	att := &convlog.Attachment{Fid: raw, Size: uint64(len(data)), MerkleRoot: bytes.Repeat([]byte{0x5a}, 32), Name: "подмена.png", Mime: "image/png"}
	squat, _, err := ns[1].eng.Log().AppendAttachment(c, "", att, att.Name, convlog.EventID{}, convlog.EventID{})
	if err != nil {
		t.Fatal(err)
	}
	// the third node gets the member's message first, then everything else the owner wrote
	if _, _, err := ns[2].eng.Log().Ingest(c, squat); err != nil {
		t.Fatal(err)
	}
	until(t, "the offer made from the member's message", func() bool {
		x, err := ns[2].app.GetFileTransfer(fid)
		return err == nil && x.Peer == ns[1].nodeHex()
	})
	for _, r := range ns[0].eng.Log().Export(c, 1<<30) {
		_, _, _ = ns[2].eng.Log().Ingest(c, r)
	}
	w.drop = nil
	w.drain()
	if ref, ok := ns[2].eng.Log().LookAttachment(c); !ok || ref.Msg.Author != peerOf(ns[0]) {
		t.Fatalf("the stand: the look's file on the third node: %v", ok)
	}
	if b, err := ns[2].app.GetGroupLookFile(ctx, id, fid); !errors.Is(err, app.ErrLookFile) || b != nil {
		t.Errorf("a transfer made from a member's message: %d bytes, %v; want ErrLookFile", len(b), err)
	}
}
