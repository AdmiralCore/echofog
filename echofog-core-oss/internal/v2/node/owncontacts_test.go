package node_test

import (
	"bytes"
	"context"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// hiddenContact is an account of its own, hidden, that the given devices keep as a contact.
func hiddenContact(t *testing.T, keepers ...*mailNode) (*mailNode, [32]byte) {
	t.Helper()
	w := mailWorldOf(t)
	newIdentity, listSeq = identity.NewThrowaway, 1
	k := chatOn(t, w, w.f, w.qM)
	k.intro(t)
	account := [32]byte(k.id.NodeID)
	for _, n := range keepers {
		n.rt.ProtectCards(func(a [32]byte) bool { return a == account })
	}
	return k, account
}

func send(t *testing.T, n *mailNode, to [32]byte, text string) {
	t.Helper()
	if _, err := n.rt.Chat().Send(context.Background(), to, &chatpb.PersonalMessageProto{Text: text}); err != nil {
		t.Fatal(err)
	}
}

// What the main device knows of a hidden contact reaches the linked one: it writes to the contact, who has no
// record in any directory, and has the pass to reach it.
func TestALinkedDeviceWritesToAHiddenContactOfTheAccount(t *testing.T) {
	a, b := ownPair(t)
	k, account := hiddenContact(t, a, b)
	if err := node.OfferIntro(a.rt, account, k.intro(t)); err != nil {
		t.Fatal(err)
	}
	secret := bytes.Repeat([]byte{7}, 16)
	if err := node.PutReachForTest(a.rt, account, k.device.ID(), secret, time.Now().Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	link(t, a, b)
	pumpAll(t, "the pass of the contact on the linked device", func() bool {
		return bytes.Equal(node.ReachSecretForTest(b.rt, k.device.ID()), secret)
	}, a, b)
	send(t, b, account, "from the linked one")
	pumpAll(t, "the letter of the linked device at the contact", func() bool { return k.got("from the linked one") }, b, k)
}

// A pass a linked device got goes to the main one and to the other linked one, and once everybody has it nothing
// more is sent about it.
func TestAPassOfALinkedDeviceReachesTheOtherDevices(t *testing.T) {
	a, b, c := ownTrio(t)
	k, account := hiddenContact(t, a, b, c)
	pumpAll(t, "the cards", func() bool {
		return b.rt.HasOwnCard(c.device.Public()) && c.rt.HasOwnCard(b.device.Public())
	}, a, b, c)
	secret := bytes.Repeat([]byte{9}, 16)
	if err := node.PutReachForTest(b.rt, account, k.device.ID(), secret, time.Now().Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	has := func(n *mailNode) bool { return bytes.Equal(node.ReachSecretForTest(n.rt, k.device.ID()), secret) }
	pumpAll(t, "the pass on A and C", func() bool { return has(a) && has(c) }, a, b, c)
	sent := node.ContactWiresForTest(a.rt) + node.ContactWiresForTest(b.rt) + node.ContactWiresForTest(c.rt)
	for range 5 {
		for _, n := range []*mailNode{a, b, c} {
			n.rt.OwnDevicesTick()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = node.MailboxReceiverTick(n.rt, ctx)
			cancel()
		}
	}
	if more := node.ContactWiresForTest(a.rt) + node.ContactWiresForTest(b.rt) + node.ContactWiresForTest(c.rt) - sent; more != 0 {
		t.Fatalf("%d more wires about a contact nothing changed of", more)
	}
}

// Only what is known of contacts is shared: a stranger the main device holds data of is not.
func TestWhatIsKnownOfAStrangerStaysOnItsDevice(t *testing.T) {
	a, b := ownPair(t)
	k, account := hiddenContact(t) // nobody keeps it
	if err := node.OfferIntro(a.rt, account, k.intro(t)); err != nil {
		t.Fatal(err)
	}
	if err := node.PutReachForTest(a.rt, account, k.device.ID(), bytes.Repeat([]byte{3}, 16), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	link(t, a, b)
	for range 3 {
		a.rt.OwnDevicesTick()
	}
	if node.ContactWiresForTest(a.rt) != 0 || node.ReachSecretForTest(b.rt, k.device.ID()) != nil {
		t.Fatal("the data of a stranger left the device")
	}
}

// The contact learns of a removal from the next letter of the account, though the removed device introduced itself
// to it with newer anchors than the main one has: the signed list counts by its own order. Then it refuses the removed
// device, whatever pass that device holds.
func TestAContactLearnsOfARemovalFromTheMainDevice(t *testing.T) {
	a, b := ownPair(t)
	k, account := hiddenContact(t, a, b)
	if err := node.OfferIntro(a.rt, account, k.intro(t)); err != nil {
		t.Fatal(err)
	}
	link(t, a, b)
	own := [32]byte(a.id.NodeID)
	send(t, a, account, "from the main one")
	pumpAll(t, "the first letter", func() bool { return k.got("from the main one") }, a, b, k)
	time.Sleep(1100 * time.Millisecond) // anchors are numbered by the second
	send(t, b, account, "from the linked one")
	pumpAll(t, "the letter of the linked device", func() bool { return k.got("from the linked one") }, a, b, k)
	if err := a.rt.RevokeDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	send(t, a, account, "after the removal")
	pumpAll(t, "the letter after the removal", func() bool { return k.got("after the removal") }, a, k)
	if !node.DeviceRevokedAtForTest(k.rt, own, b.device.ID()) {
		t.Fatal("the contact does not know the device is removed")
	}
	// what the contact answers goes to the devices that stayed only
	send(t, k, own, "the answer after the removal")
	pumpAll(t, "the answer at the main device", func() bool { return a.got("the answer after the removal") }, a, k)
	for range 20 {
		k.rt.RetryChat(nil)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = node.MailboxReceiverTick(b.rt, ctx)
		cancel()
		time.Sleep(50 * time.Millisecond)
	}
	if b.got("the answer after the removal") {
		t.Fatal("the removed device was given the answer of the contact")
	}
	// the removed device writes: it learns where it stands, and the contact takes nothing of it
	_, _ = b.rt.Chat().Send(context.Background(), account, &chatpb.PersonalMessageProto{Text: "from the removed one"})
	pumpAll(t, "the removed device knowing it", b.rt.Revoked, b, k)
	for range 20 {
		b.rt.RetryChat(nil)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = node.MailboxReceiverTick(k.rt, ctx)
		cancel()
		time.Sleep(50 * time.Millisecond)
	}
	if k.got("from the removed one") {
		t.Fatal("the contact took a letter of a removed device")
	}
}
