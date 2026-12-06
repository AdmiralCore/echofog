package node_test

import (
	"bytes"
	"context"
	"strings"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
)

// MULTIDEVICE-2B-1: the new device has no account yet, so it starts a guest node (a throwaway account, in memory) with a link
// of its own; the main device writes the linking to that link over a relay, in letters of chat/2.
func TestAGuestNodeTakesALinkingOverARelay(t *testing.T) {
	w := newMailboxWorld(t)
	guest, main := chatOn(t, w, w.m, w.qF), chatOn(t, w, w.f, w.qM)
	guest.intro(t)
	main.intro(t)
	if guest.id.NodeID == main.id.NodeID {
		t.Fatal("the guest is the main device's account")
	}

	// the new device: its invitation names the guest node and the link of the guest
	var raw []byte
	guest.fetch(t, "the queue of the guest's link", func() bool {
		var err error
		raw, err = guest.rt.LinkIntro("devlink", time.Now().Add(devlink.Term), false)
		return err == nil
	})
	pending, err := devlink.Begin([]byte("the key of the new device"), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	account := [32]byte(guest.id.NodeID)
	pending.SetGuest(account[:], raw)
	qr := pending.Invitation().String()

	// the main device reads the QR, takes the guest's link in and writes letters to it
	inv, err := devlink.ParseInvitation(qr)
	if err != nil {
		t.Fatal(err)
	}
	li, err := chatpb.ParseLinkIntro(inv.GuestIntro)
	if err != nil {
		t.Fatal(err)
	}
	if err := main.rt.OfferLink(account, li); err != nil {
		t.Fatal(err)
	}
	out := &devlink.Outbox{Send: func(text string) error {
		id, err := main.rt.Chat().Send(context.Background(), account, &chatpb.PersonalMessageProto{Text: text})
		if err != nil {
			return err
		}
		waitFor(t, 40*time.Second, "the letter went to a mailbox", func() bool {
			main.rt.RetryChat(nil)
			st, _ := main.rt.Chat().Status(id)
			return st == chat.StateMailbox || st == chat.StateDelivered
		})
		return nil
	}}
	var reg devlink.Registry
	approval, err := reg.Scan(qr, out, time.Now())
	if err != nil {
		t.Fatal(err)
	}

	// the guest reads its letters and feeds them to the channel of the new device
	var inbox devlink.Inbox
	seen := 0
	pump := func() {
		guest.mu.Lock()
		defer guest.mu.Unlock()
		for ; seen < len(guest.texts); seen++ {
			inbox.Take(guest.texts[seen])
		}
	}
	var code string
	guest.fetch(t, "the answer of the main device", func() bool {
		pump()
		code, _ = pending.Poll(&inbox, time.Now())
		return code != ""
	})
	if code != approval.Code() {
		t.Fatalf("the codes differ: %s and %s", code, approval.Code())
	}
	pending.Matched(true)
	pk := &devlink.Package{Root: bytes.Repeat([]byte{7}, 64), Copy: bytes.Repeat([]byte("copy"), 3000), List: []byte("the list")}
	if err := approval.Send(out, pk, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	var got *devlink.Package
	guest.fetch(t, "the package", func() bool {
		pump()
		p, ok, err := pending.Receive(&inbox, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		got = p
		return ok
	})
	if !bytes.Equal(got.Root, pk.Root) || !bytes.Equal(got.Copy, pk.Copy) || string(got.List) != "the list" {
		t.Fatal("the package changed on the way")
	}
	// what crossed the relay was letters of the channel, and the sealed package shows nothing of what it holds
	guest.mu.Lock()
	defer guest.mu.Unlock()
	for _, text := range guest.texts {
		if !strings.HasPrefix(text, "fogl1|") || strings.Contains(text, "the list") || strings.Contains(text, "copycopy") {
			t.Fatalf("an odd letter: %.60q", text)
		}
	}
}
