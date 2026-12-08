package node_test

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// ownWorld is what ownPair built, for a test that adds a device to it.
type ownWorld struct {
	w     *mailboxWorld
	seeds identity.ThrowawaySeeds
}

var ownWorlds = map[*testing.T]ownWorld{}

func mailWorldOf(t *testing.T) *mailboxWorld               { return ownWorlds[t].w }
func identitySeedsOf(t *testing.T) identity.ThrowawaySeeds { return ownWorlds[t].seeds }

// ownPair is a main device and a linked one of one account, each with its own queues on a mailbox server and nothing
// else between them: no directory (DHT) and no session (MULTIDEVICE-OWN-CHANNEL).
func ownPair(t *testing.T) (a, b *mailNode) {
	t.Helper()
	oldIdentity, oldSeq := newIdentity, listSeq
	t.Cleanup(func() { newIdentity, listSeq = oldIdentity, oldSeq })
	first, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	second, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	second.Account = first.Account
	w := newMailboxWorld(t)
	ownWorlds[t] = ownWorld{w: w, seeds: first}
	t.Cleanup(func() { delete(ownWorlds, t) })
	listSeq = 1
	newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(first) }
	a = chatOn(t, w, w.m, w.qF)
	newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(second) }
	b = chatOn(t, w, w.f, w.qM)
	if _, err := a.rt.AddLinkedDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	list, err := node.CurrentDeviceListForTest(a.rt)
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(list, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := b.rt.AddOwnDeviceListForTest(dl.Env.Raw); err != nil {
		t.Fatal(err)
	}
	a.intro(t)
	b.intro(t)
	return a, b
}

// pump runs both devices until done.
func pump(t *testing.T, what string, a, b *mailNode, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		for _, n := range []*mailNode{a, b} {
			n.rt.OwnDevicesTick()
			n.rt.RetryChat(nil)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = node.MailboxReceiverTick(n.rt, ctx)
			cancel()
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// link does what the package of a device link does: the new device gets the card of the main one.
func link(t *testing.T, a, b *mailNode) {
	t.Helper()
	var card []byte
	a.fetch(t, "the card of the main device", func() bool {
		var err error
		card, err = a.rt.OwnCardFor(b.device.Public())
		return err == nil
	})
	if len(card) > devlink.MaxDeviceCard {
		t.Fatalf("a card of %d bytes", len(card))
	}
	if err := b.rt.TakeOwnCard(card); err != nil {
		t.Fatalf("the card of the package: %v", err)
	}
	pump(t, "the cards of both", a, b, func() bool {
		return a.rt.HasOwnCard(b.device.Public()) && b.rt.HasOwnCard(a.device.Public())
	})
}

func TestOwnDevicesExchangeCardsAndACopyArrivesWithoutADirectory(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)

	n := a.rt.Chat().SendOwn(&chatpb.PersonalMessageProto{Text: "a copy of what was said to C", Metadata: "fogself1:00"}, time.Hour)
	if n != 1 {
		t.Fatalf("copies queued: %d", n)
	}
	pump(t, "the copy on the linked device", a, b, func() bool { return b.got("a copy of what was said to C") })
}

func TestARevokedDeviceLearnsItByItsQueue(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)

	start := time.Now()
	if err := a.rt.RevokeDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	pump(t, "the removed device knowing it", a, b, b.rt.Revoked)
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("it took %s", took)
	}
	if r := b.rt.DeviceRole(); r.Writer || r.Listed {
		t.Fatalf("the removed device: %+v", r)
	}
	if n := a.rt.Chat().SendOwn(&chatpb.PersonalMessageProto{Text: "after", Metadata: "fogself1:00"}, time.Hour); n != 0 {
		t.Fatalf("copies still go to the removed device: %d", n)
	}
}

func TestACardOfAStrangeDeviceOrAnOldOneIsRefused(t *testing.T) {
	a, b := ownPair(t)
	var first []byte
	b.fetch(t, "the card", func() bool {
		var err error
		first, err = b.rt.OwnCardFor(a.device.Public())
		return err == nil
	})
	if again, err := b.rt.OwnCardFor(a.device.Public()); err != nil || !bytes.Equal(again, first) {
		t.Fatalf("a card that says the same is a new one (%v)", err)
	}
	if err := a.rt.TakeOwnCard(first); err != nil {
		t.Fatalf("a card of a listed device: %v", err)
	}
	if err := a.rt.TakeOwnCard(first); !errors.Is(err, node.ErrOldCard) {
		t.Fatalf("the same card again: %v", err)
	}
	bad := append([]byte(nil), first...)
	bad[len(bad)-1] ^= 1
	if err := a.rt.TakeOwnCard(bad); err == nil {
		t.Fatal("a card with a broken signature was taken")
	}
	if err := a.rt.RevokeDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	if err := a.rt.TakeOwnCard(first); !errors.Is(err, node.ErrStrangeCard) {
		t.Fatalf("a card of a device not in the list: %v", err)
	}
}

// A copy of a direct chat is of no use on a device that cannot tell whose chat it is: it brings the signed list of the
// contact, which names the contact's key.
func TestACopyBringsTheKeyOfTheContact(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	c, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Destroy)
	raw, err := c.DeviceList(1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.rt.AddOwnDeviceListForTest(raw); err != nil {
		t.Fatal(err)
	}
	of, err := objects.VerifyDeviceList(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	id := node.NodeID(of.NodeID)
	if b.rt.Cards().Devices(id) != nil {
		t.Fatal("B knows C already")
	}
	meta := "fogself1:" + hex.EncodeToString(id[:])
	if n := a.rt.Chat().SendOwn(&chatpb.PersonalMessageProto{Text: "copy", Metadata: meta}, time.Hour); n != 1 {
		t.Fatalf("copies queued: %d", n)
	}
	pump(t, "the copy", a, b, func() bool { return b.got("copy") })
	if b.rt.Cards().Devices(id) == nil {
		t.Fatal("B does not know whose chat the copy is of")
	}
}

// The list keeps every removal; the card must fit however many there were.
func TestTheCardFitsAfterManyRemovals(t *testing.T) {
	a, b := ownPair(t)
	for i := 0; i < 61; i++ { // 63 lanes: the two devices of the test and these
		d, err := identity.NewDevice()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.rt.AddLinkedDevice(d.Public()); err != nil {
			t.Fatal(err)
		}
		if err := a.rt.RevokeDevice(d.Public()); err != nil {
			t.Fatal(err)
		}
		d.Destroy()
	}
	list, err := node.CurrentDeviceListForTest(a.rt)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.rt.AddOwnDeviceListForTest(list); err != nil {
		t.Fatal(err)
	}
	a.intro(t)
	b.intro(t)
	var card []byte
	a.fetch(t, "the card of the main device", func() bool {
		card, err = a.rt.OwnCardFor(b.device.Public())
		return err == nil
	})
	if err := b.rt.TakeOwnCard(card); err != nil {
		t.Fatalf("a card of %d bytes: %v", len(card), err)
	}
	t.Logf("SIZES card=%d intro=%d list=%d", len(card), proto.Size(a.intro(t)), len(list))
}
