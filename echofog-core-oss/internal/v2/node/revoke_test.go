package node_test

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// revokeWorld is a main device A and a linked device B of one account (DEVICE-REVOKE-1).
type revokeWorld struct {
	t     *testing.T
	a, b  *testNode
	seeds identity.ThrowawaySeeds
}

func newRevokeWorld(t *testing.T) *revokeWorld {
	oldIdentity, oldSeq := newIdentity, listSeq
	t.Cleanup(func() { newIdentity, listSeq = oldIdentity, oldSeq })
	seeds, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	second, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	second.Account = seeds.Account
	device := func(s identity.ThrowawaySeeds) *testNode {
		newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
		listSeq = 1
		return newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {})
	}
	w := &revokeWorld{t: t, a: device(seeds), b: device(second), seeds: seeds}
	if _, err := w.a.rt.AddLinkedDevice(w.b.device.Public()); err != nil {
		t.Fatal(err)
	}
	w.hand(w.a, w.b)
	if r := w.b.rt.DeviceRole(); !r.Listed || r.Writer {
		t.Fatalf("the linked device: %+v", r)
	}
	return w
}

func (w *revokeWorld) list(n *testNode) *objects.DeviceList {
	w.t.Helper()
	raw, err := node.CurrentDeviceListForTest(n.rt)
	if err != nil {
		w.t.Fatal(err)
	}
	dl, err := objects.VerifyDeviceList(raw, time.Now())
	if err != nil {
		w.t.Fatal(err)
	}
	return dl
}

func (w *revokeWorld) hand(from, to *testNode) {
	w.t.Helper()
	if err := to.rt.AddOwnDeviceListForTest(w.list(from).Env.Raw); err != nil {
		w.t.Fatal(err)
	}
}

// signed is a list of the account's key made outside the two nodes, newer than after.
func (w *revokeWorld) signed(after uint64, devices ...keys.AKey) []byte {
	w.t.Helper()
	tw, err := identity.ThrowawayFromSeeds(w.seeds)
	if err != nil {
		w.t.Fatal(err)
	}
	var entries []identity.DeviceEntry
	for i, k := range devices {
		entries = append(entries, identity.DeviceEntry{Key: k, Added: time.Now(), Primary: i == 0})
	}
	raw, err := tw.Account.SealDeviceList(after+10, uint64(time.Now().Add(identity.DeviceListLifetime).Unix()), entries)
	if err != nil {
		w.t.Fatal(err)
	}
	return raw
}

func TestTheMainDeviceRevokesALostOne(t *testing.T) {
	w := newRevokeWorld(t)
	before := w.list(w.a)
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); err != nil {
		t.Fatal(err)
	}
	after := w.list(w.a)
	if after.Env.Seq <= before.Env.Seq || after.Contains(w.b.device.Public()) || !after.Contains(w.a.device.Public()) {
		t.Fatalf("seq %d after %d, B listed: %v", after.Env.Seq, before.Env.Seq, after.Contains(w.b.device.Public()))
	}
	if w.a.rt.Revoked() || w.b.rt.Revoked() {
		t.Fatal("revoked before the list arrived, or the wrong device")
	}
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); err != nil {
		t.Fatalf("a second time: %v", err)
	}

	// B comes online and meets the new list: it does not put itself back, writes nothing and knows why
	w.hand(w.a, w.b)
	got := w.list(w.b)
	if got.Contains(w.b.device.Public()) || got.Env.Seq != after.Env.Seq {
		t.Fatalf("the revoked device signed itself back (seq %d, not %d)", got.Env.Seq, after.Env.Seq)
	}
	if !w.b.rt.Revoked() {
		t.Fatal("the revoked device does not know")
	}
	if r := w.b.rt.DeviceRole(); r.Writer || r.Primary || r.Listed {
		t.Fatalf("the revoked device: %+v", r)
	}
	w.b.rt.SetCaughtUpCheck(func() bool { return true })
	if err := w.b.rt.MakeDevicePrimary(); !errors.Is(err, node.ErrRevoked) {
		t.Fatalf("a revoked device took the role: %v", err)
	}
	// not a copy made by a link (the test node has no mark): nothing to erase
	if w.b.rt.RevokedCopy() {
		t.Fatal("a profile without the mark of a link is to be erased")
	}
}

func TestWhoMayNotBeRevoked(t *testing.T) {
	w := newRevokeWorld(t)
	if err := w.b.rt.RevokeDevice(w.a.device.Public()); !errors.Is(err, node.ErrNotPrimary) {
		t.Fatalf("a device that is not the main one: %v", err)
	}
	if err := w.a.rt.RevokeDevice(w.a.device.Public()); !errors.Is(err, node.ErrRevokeSelf) {
		t.Fatalf("itself: %v", err)
	}
	other, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Destroy()
	if err := w.a.rt.RevokeDevice(other.Public()); !errors.Is(err, node.ErrNoSuchDevice) {
		t.Fatalf("a stranger: %v", err)
	}
}

// A list that brings the removed device back (signed by it, or by a device that had not heard) is signed over again.
func TestARevocationStays(t *testing.T) {
	w := newRevokeWorld(t)
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); err != nil {
		t.Fatal(err)
	}
	back := w.signed(w.list(w.a).Env.Seq, w.a.device.Public(), w.b.device.Public())
	if err := w.a.rt.AddOwnDeviceListForTest(back); err != nil {
		t.Fatal(err)
	}
	got := w.list(w.a)
	if got.Contains(w.b.device.Public()) || !got.Contains(w.a.device.Public()) {
		t.Fatal("the removed device came back")
	}
}

// A list that shares no device with the one this device was in is a profile restored on an empty directory, not a
// revocation: nothing is to be erased for it, the device adds itself as before.
func TestAListOfARestoredProfileRevokesNothing(t *testing.T) {
	w := newRevokeWorld(t)
	other, err := identity.NewDevice()
	if err != nil {
		t.Fatal(err)
	}
	defer other.Destroy()
	raw := w.signed(w.list(w.b).Env.Seq, other.Public())
	if err := w.b.rt.AddOwnDeviceListForTest(raw); err != nil {
		t.Fatal(err)
	}
	if got := w.list(w.b); !got.Contains(w.b.device.Public()) || w.b.rt.Revoked() {
		t.Fatal("a restored profile cut this device off")
	}
}
