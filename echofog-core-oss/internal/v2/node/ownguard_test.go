package node_test

import (
	"bytes"
	"encoding/base64"
	"errors"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/chat"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/devlink"
	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// signedList is a list signed with the account key as a device that was removed can sign one: it holds the key too. by
// signs it with its device key, from the list known; the first of devices is the primary one.
func signedList(t *testing.T, account *identity.Account, by *identity.Device, known *objects.DeviceList, seq uint64, takeover bool, devices ...keys.AKey) []byte {
	t.Helper()
	var entries []identity.DeviceEntry
	for i, k := range devices {
		e := identity.DeviceEntry{Key: k, Added: time.Now(), Primary: i == 0}
		for _, d := range known.Devices() {
			if bytes.Equal(d.GetKey(), k) {
				e.Lane = d.GetLane()
			}
		}
		entries = append(entries, e)
	}
	reset := known.ResetSeq()
	if takeover {
		reset = seq
	}
	draft, err := account.SealDeviceListWith(seq, uint64(time.Now().Add(identity.DeviceListLifetime).Unix()), entries, nil, reset)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := account.SignDeviceList(draft, known, by)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func listOf(t *testing.T, n *testNode) *objects.DeviceList {
	t.Helper()
	dl, err := node.AccountListForTest(n.rt)
	if err != nil || dl == nil {
		t.Fatal("no list", err)
	}
	return dl
}

func listWire(raw []byte) string { return devlink.ListPrefix + base64.StdEncoding.EncodeToString(raw) }

// The probes of the acceptance of 1054: B is removed and puts lists into the queue of A.
func TestARemovedDeviceCannotPutItsListThroughTheQueue(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	before := listOf(t, a.testNode)
	if err := a.rt.RevokeDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	x, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Destroy)
	now := listOf(t, a.testNode)
	seq := now.Env.Seq
	own, other := a.device.Public(), x.Device.Public()
	for what, raw := range map[string][]byte{
		"[A, X]":                  signedList(t, b.account, b.device, before, seq+100, false, own, other),
		"[X] without A":           signedList(t, b.account, b.device, before, seq+200, false, other),
		"a takeover by B":         signedList(t, b.account, b.device, now, seq+300, true, b.device.Public()),
		"a takeover by a new key": signedList(t, b.account, x.Device, now, seq+400, true, other),
	} {
		for _, from := range [][32]byte{b.device.ID(), x.Device.ID()} {
			if err := node.DeliverOwnWireForTest(a.rt, from, listWire(raw)); err != nil {
				t.Fatal(err)
			}
		}
		if dl := listOf(t, a.testNode); dl.Contains(other) || !dl.Contains(own) || a.rt.Revoked() {
			t.Fatalf("%s was taken from the queue", what)
		}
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
	// the known limit (threat model): a takeover by a new key that is found in the directory is taken
	if err := a.rt.AddOwnDeviceListForTest(signedList(t, b.account, x.Device, listOf(t, a.testNode), seq+500, true, other)); err != nil {
		t.Fatal(err)
	}
	_ = listOf(t, a.testNode)
	if !a.rt.Revoked() {
		t.Fatal("the takeover from the directory was not taken")
	}
}

// A device of the list that is not the main one adds nobody, and what is signed after goes above its list.
func TestAListThatAddsADeviceIsTakenOnlyFromTheMainDevice(t *testing.T) {
	a, b := ownPair(t)
	link(t, a, b)
	x, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(x.Destroy)
	cur := listOf(t, a.testNode)
	seq := cur.Env.Seq
	raw := signedList(t, b.account, b.device, cur, seq+100, false, a.device.Public(), b.device.Public(), x.Device.Public())
	if err := a.rt.AddOwnDeviceListForTest(raw); !errors.Is(err, objects.ErrListRefused) {
		t.Fatal("the list was not refused:", err)
	}
	dl := listOf(t, a.testNode)
	if dl.Contains(x.Device.Public()) {
		t.Fatal("a device was added by nobody who may")
	}
	if dl.Env.Seq <= seq+100 {
		t.Fatalf("the refused list stays on top: seq %d", dl.Env.Seq)
	}
}

// After a removal the devices write into a new queue; a list that lies in the one left behind is not taken.
func TestARemovalMovesTheQueueAndTheOldOneBringsNoList(t *testing.T) {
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
	old := node.OwnSlotForTest(a.rt)
	card, err := a.rt.OwnCardFor(c.Device.Public())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.rt.RevokeDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	if node.OwnSlotForTest(a.rt) == old {
		t.Fatal("the queue kept its name")
	}
	after, err := a.rt.OwnCardFor(c.Device.Public())
	if err != nil {
		t.Fatal(err)
	}
	if queueIn(t, card) == queueIn(t, after) {
		t.Fatal("the card names the queue the removed device knows")
	}
	// the main device hands the role to C, which signs; its list comes to A through the queue left behind, then the present one
	cur := listOf(t, a.testNode)
	handed := signedList(t, a.account, a.device, cur, cur.Env.Seq+100, false, c.Device.Public(), a.device.Public())
	if err := node.DeliverOwnWireFromQueueForTest(a.rt, old, c.Device.ID(), listWire(handed)); err != nil {
		t.Fatal(err)
	}
	if listOf(t, a.testNode).Env.Seq >= cur.Env.Seq+100 {
		t.Fatal("a list from the queue left behind was taken")
	}
	if err := node.DeliverOwnWireFromQueueForTest(a.rt, node.OwnSlotForTest(a.rt), c.Device.ID(), listWire(handed)); err != nil {
		t.Fatal(err)
	}
	if listOf(t, a.testNode).Env.Seq < cur.Env.Seq+100 {
		t.Fatal("a list from the present queue was not taken")
	}
}

func queueIn(t *testing.T, card []byte) string {
	t.Helper()
	c, err := devlink.OpenDeviceCard(card)
	if err != nil {
		t.Fatal(err)
	}
	li := &chatpb.LinkIntro{}
	if err := proto.Unmarshal(c.Intro, li); err != nil {
		t.Fatal(err)
	}
	return string(li.GetQueue().GetQueue())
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
	main, copyOf := w.another(node.RestoredKey), w.another(node.LinkedKey)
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
