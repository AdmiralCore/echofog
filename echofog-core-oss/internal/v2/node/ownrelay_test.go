package node_test

import (
	"context"
	"encoding/base64"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// pumpAll runs the devices until done.
func pumpAll(t *testing.T, what string, done func() bool, ns ...*mailNode) {
	t.Helper()
	deadline := time.Now().Add(40 * time.Second)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		for _, n := range ns {
			n.rt.OwnDevicesTick()
			n.rt.RetryChat(nil)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			_ = node.MailboxReceiverTick(n.rt, ctx)
			cancel()
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// ownTrio is a main device and two linked ones, all hidden: nothing but their queues is between them.
func ownTrio(t *testing.T) (a, b, c *mailNode) {
	t.Helper()
	a, b = ownPair(t)
	link(t, a, b)
	third, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	third.Account = identitySeedsOf(t).Account
	w := mailWorldOf(t)
	newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(third) }
	listSeq = 1
	c = chatOn(t, w, w.f, w.qM)
	if _, err := a.rt.AddLinkedDevice(c.device.Public()); err != nil {
		t.Fatal(err)
	}
	if err := c.rt.AddOwnDeviceListForTest(listOf(t, a.testNode).Env.Raw); err != nil {
		t.Fatal(err)
	}
	c.intro(t)
	link(t, a, c)
	return a, b, c
}

// The main device gives every device the cards of the others, so two linked devices write to each other, and go on
// doing so, and renewing their cards, when the main one is away.
func TestLinkedDevicesMeetByTheCardsOfTheMainOne(t *testing.T) {
	a, b, c := ownTrio(t)
	pumpAll(t, "the cards of the two linked devices", func() bool {
		return b.rt.HasOwnCard(c.device.Public()) && c.rt.HasOwnCard(b.device.Public())
	}, a, b, c)

	// the main device is away from here on
	if n := b.rt.Chat().SendOwn(&chatpb.PersonalMessageProto{Text: "from B", Metadata: "test"}, time.Hour); n != 2 {
		t.Fatalf("copies queued: %d", n)
	}
	pumpAll(t, "the copy of B on C", func() bool { return c.got("from B") }, b, c)
	was := node.OwnCardSeqForTest(c.rt, b.device.ID())
	time.Sleep(1100 * time.Millisecond) // cards are numbered by the second
	if err := node.AgeOwnCardForTest(b.rt, 8*24*time.Hour); err != nil {
		t.Fatal(err)
	}
	pumpAll(t, "the newer card of B on C", func() bool { return node.OwnCardSeqForTest(c.rt, b.device.ID()) > was }, b, c)
}

// A card is taken from its device or from the present main device, from nobody else.
func TestACardIsTakenFromItsDeviceOrTheMainOne(t *testing.T) {
	a, b, c := ownTrio(t)
	d, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Destroy)
	if _, err := a.rt.AddLinkedDevice(d.Device.Public()); err != nil {
		t.Fatal(err)
	}
	if err := b.rt.AddOwnDeviceListForTest(listOf(t, a.testNode).Env.Raw); err != nil {
		t.Fatal(err)
	}
	card, err := c.rt.OwnCardFor(a.device.Public())
	if err != nil {
		t.Fatal(err)
	}
	read, err := devlink.OpenDeviceCard(card)
	if err != nil {
		t.Fatal(err)
	}
	wire := func(seq uint64) string {
		raw, err := devlink.SealDeviceCard(c.device.Sign, c.device.Public(), seq, read.Intro)
		if err != nil {
			t.Fatal(err)
		}
		return devlink.CardPrefix + base64.StdEncoding.EncodeToString(raw)
	}
	if err := node.DeliverOwnWireForTest(b.rt, d.Device.ID(), wire(read.Seq+100)); err != nil {
		t.Fatal(err)
	}
	if got := node.OwnCardSeqForTest(b.rt, c.device.ID()); got >= read.Seq+100 {
		t.Fatal("a card passed on by a device that is not the main one was taken")
	}
	if err := node.DeliverOwnWireForTest(b.rt, a.device.ID(), wire(read.Seq+200)); err != nil {
		t.Fatal(err)
	}
	if got := node.OwnCardSeqForTest(b.rt, c.device.ID()); got != read.Seq+200 {
		t.Fatalf("the card the main device passed on was not taken: seq %d", got)
	}
}

// A hidden node stores nothing in the DHT, the records for its own devices included (dht.md §7).
func TestAHiddenDeviceLeavesNoRecordInTheDHT(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	a.rt.OwnDevicesTick()
	b.rt.OwnDevicesTick()
	for _, n := range []*mailNode{a, b} {
		if got := n.rt.DHT().Pending(); got != 0 {
			t.Fatalf("a hidden node registered %d records", got)
		}
	}
}
