package node_test

import (
	"encoding/base64"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/chat"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// forged is a list signed with the account key as a device that was removed can sign one: it holds the key too.
func forged(t *testing.T, account *identity.Account, seq, reset uint64, devices ...keys.AKey) []byte {
	t.Helper()
	var entries []identity.DeviceEntry
	for i, k := range devices {
		entries = append(entries, identity.DeviceEntry{Key: k, Added: time.Now(), Primary: i == 0})
	}
	raw, err := account.SealDeviceListWith(seq, uint64(time.Now().Add(identity.DeviceListLifetime).Unix()), entries, nil, reset)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func listOf(t *testing.T, n *testNode) *objects.DeviceList {
	t.Helper()
	raw, err := node.CurrentDeviceListForTest(n.rt)
	if err != nil {
		t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(raw, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return dl
}

// The probe of the acceptance of 1054: B is removed and puts the list [A, X], numbered above, into the queue of A.
func TestARemovedDeviceCannotPutItsListThroughTheQueue(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	if err := a.rt.RevokeDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	x, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Destroy)
	seq := listOf(t, a.testNode).Env.Seq
	raw := forged(t, b.account, seq+100, 0, a.device.Public(), x.Device.Public())
	if err := node.DeliverOwnWireForTest(a.rt, b.device.ID(), devlink.ListPrefix+base64.StdEncoding.EncodeToString(raw)); err != nil {
		t.Fatal(err)
	}
	dl := listOf(t, a.testNode)
	if dl.Contains(x.Device.Public()) || !dl.IsRevoked(b.device.Public()) {
		t.Fatal("the list of a removed device was taken")
	}
	// nothing else it says is heard either
	passed := 0
	count := func(chat.Incoming) error { passed++; return nil }
	if err := node.DeliverOwnWireForTest(a.rt, b.device.ID(), "fogsync1:", count); err != nil {
		t.Fatal(err)
	}
	if passed != 0 {
		t.Fatal("a wire of a removed device was passed on")
	}
	// nor a reset it signs with its own key
	reset, err := b.account.CountersignDeviceList(forged(t, b.account, seq+200, seq+200, x.Device.Public()), b.device)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.rt.AddOwnDeviceListForTest(reset); err != nil {
		t.Fatal(err)
	}
	if dl := listOf(t, a.testNode); dl.Contains(x.Device.Public()) || a.rt.Revoked() {
		t.Fatal("the reset of a removed device was taken")
	}
}

// The same list read from the directory, or in a card: no device of the account that may add devices signed it.
func TestAListThatAddsADeviceIsTakenOnlyFromTheMainDevice(t *testing.T) {
	a, b := ownPair(t)
	x, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Destroy)
	seq := listOf(t, a.testNode).Env.Seq
	raw := forged(t, b.account, seq+100, 0, a.device.Public(), b.device.Public(), x.Device.Public())
	if err := a.rt.AddOwnDeviceListForTest(raw); err != nil {
		t.Fatal(err)
	}
	dl := listOf(t, a.testNode)
	if dl.Contains(x.Device.Public()) {
		t.Fatal("a device was added by nobody who may")
	}
	if dl.Env.Seq <= seq+100 {
		t.Fatalf("the refused list stays on top: seq %d", dl.Env.Seq)
	}
}

// After a month of silence the kept list has run out; the devices it names are still the devices of the account.
func TestAListThatRanOutStillNamesItsDevices(t *testing.T) {
	w := newRevokeWorld(t)
	past := time.Now().Add(-40 * 24 * time.Hour)
	tw, err := identity.ThrowawayFromSeeds(w.seeds)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	main, copyOf := w.another(), w.another()
	raw, err := tw.Account.SealDeviceList(uint64(past.Unix()), uint64(past.Add(identity.DeviceListLifetime).Unix()), []identity.DeviceEntry{
		{Key: main.device.Public(), Added: past, Primary: true},
		{Key: copyOf.device.Public(), Added: past},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []*testNode{main, copyOf} {
		node.KeepDeviceListForTest(t, n.rt, raw)
		dl := listOf(t, n)
		if !dl.Contains(main.device.Public()) || !dl.Contains(copyOf.device.Public()) {
			t.Fatalf("a device was dropped from the list that ran out: %d devices", len(dl.Devices()))
		}
	}
}

// A device gives its own card only (the acceptance's mutation of this check stayed green).
func TestACardSentByAnotherDeviceIsRefused(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	c, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(c.Destroy)
	if _, err := a.rt.AddLinkedDevice(c.Device.Public()); err != nil {
		t.Fatal(err)
	}
	card, err := b.rt.OwnCardFor(a.device.Public())
	if err != nil {
		t.Fatal(err)
	}
	read, err := devlink.OpenDeviceCard(card)
	if err != nil {
		t.Fatal(err)
	}
	newer, err := devlink.SealDeviceCard(b.device.Sign, b.device.Public(), read.Seq+100, read.Intro)
	if err != nil {
		t.Fatal(err)
	}
	wire := devlink.CardPrefix + base64.StdEncoding.EncodeToString(newer)
	if err := node.DeliverOwnWireForTest(a.rt, c.Device.ID(), wire); err != nil {
		t.Fatal(err)
	}
	if got := node.OwnCardSeqForTest(a.rt, b.device.ID()); got >= read.Seq+100 {
		t.Fatal("a card sent by another device was taken")
	}
	if err := node.DeliverOwnWireForTest(a.rt, b.device.ID(), wire); err != nil {
		t.Fatal(err)
	}
	if got := node.OwnCardSeqForTest(a.rt, b.device.ID()); got != read.Seq+100 {
		t.Fatalf("the card of the device itself was not taken: seq %d", got)
	}
}
