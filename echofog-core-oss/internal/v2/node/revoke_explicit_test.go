package node_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// 1047b: a device is removed only when a signed list says so (revoked, reset_seq). A list that merely lacks it is old or
// of somebody who does not know it: it waits and erases nothing.

// another is one more device of the account of w, not listed anywhere yet.
func (w *revokeWorld) another() *testNode {
	w.t.Helper()
	s, err := identity.NewThrowawaySeeds()
	if err != nil {
		w.t.Fatal(err)
	}
	s.Account = w.seeds.Account
	newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
	listSeq = 1
	return newTestNodeFull(w.t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {})
}

// sealed is a list of the account's key made outside the nodes, newer than after, with what it says it removed.
func (w *revokeWorld) sealed(after uint64, revoked []keys.AKey, reset uint64, devices ...keys.AKey) []byte {
	w.t.Helper()
	tw, err := identity.ThrowawayFromSeeds(w.seeds)
	if err != nil {
		w.t.Fatal(err)
	}
	var entries []identity.DeviceEntry
	for i, k := range devices {
		entries = append(entries, identity.DeviceEntry{Key: k, Added: time.Now(), Primary: i == 0})
	}
	var gone [][]byte
	for _, k := range revoked {
		gone = append(gone, k)
	}
	raw, err := tw.Account.SealDeviceListWith(after+10, uint64(time.Now().Add(identity.DeviceListLifetime).Unix()), entries, gone, reset)
	if err != nil {
		w.t.Fatal(err)
	}
	return raw
}

// by is raw as signed by the device n.
func (w *revokeWorld) by(n *testNode, raw []byte) []byte {
	w.t.Helper()
	tw, err := identity.ThrowawayFromSeeds(w.seeds)
	if err != nil {
		w.t.Fatal(err)
	}
	out, err := tw.Account.CountersignDeviceList(raw, n.device)
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

func (w *revokeWorld) give(n *testNode, raw []byte) {
	w.t.Helper()
	if err := n.rt.AddOwnDeviceListForTest(raw); err != nil {
		w.t.Fatal(err)
	}
}

func mustStay(t *testing.T, n *testNode, why string) {
	t.Helper()
	if n.rt.Revoked() || n.rt.RevokedCopy() {
		t.Fatalf("%s removed the device", why)
	}
}

// The first probe of the review: the account is restored somewhere without the directory, the list of the restored
// profile holds it alone. The main device does not take it and nobody is removed.
func TestARestoreElsewhereRemovesNobody(t *testing.T) {
	w := newRevokeWorld(t)
	node.MarkLinkedForTest(w.b.rt)
	c := w.another()
	restored := w.by(c, w.sealed(w.list(w.a).Env.Seq, nil, 0, c.device.Public()))
	w.give(w.a, restored)
	w.give(w.b, restored)
	for _, n := range []*testNode{w.a, w.b} {
		mustStay(t, n, "a list of a restored profile")
		got := w.list(n)
		if !got.Contains(w.a.device.Public()) || !got.Contains(w.b.device.Public()) || got.Contains(c.device.Public()) {
			t.Fatal("the list of a restored profile was taken")
		}
	}
}

// A copy that a list of the main device lacks, and does not remove, waits: it signs no list of its own.
func TestACopyThatTheListLacksWaits(t *testing.T) {
	w := newRevokeWorld(t)
	node.MarkLinkedForTest(w.b.rt)
	_ = w.list(w.b)
	lacking := w.by(w.a, w.sealed(w.list(w.a).Env.Seq, nil, 0, w.a.device.Public()))
	w.give(w.b, lacking)
	mustStay(t, w.b, "a list that lacks it")
	if got := w.list(w.b); got.Contains(w.b.device.Public()) {
		t.Fatal("a copy that is not in the list signed itself in instead of waiting")
	}
	if r := w.b.rt.DeviceRole(); r.Writer || r.Listed {
		t.Fatalf("a device that is not in the list: %+v", r)
	}
}

// The second probe: a device that was long off renews a list from before B was linked.
func TestAnOldListRenewedRemovesNobody(t *testing.T) {
	w := newRevokeWorld(t)
	node.MarkLinkedForTest(w.b.rt)
	d := w.another()
	w.give(w.b, w.by(w.a, w.sealed(w.list(w.b).Env.Seq, nil, 0, w.a.device.Public(), d.device.Public())))
	_ = w.list(w.b)
	mustStay(t, w.b, "an old list signed again")
}

func TestAnExplicitRevocationErasesTheCopy(t *testing.T) {
	w := newRevokeWorld(t)
	node.MarkLinkedForTest(w.b.rt)
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); err != nil {
		t.Fatal(err)
	}
	after := w.list(w.a)
	if !after.IsRevoked(w.b.device.Public()) {
		t.Fatal("the list does not say it removed B")
	}
	w.hand(w.a, w.b)
	if !w.b.rt.Revoked() || !w.b.rt.RevokedCopy() {
		t.Fatal("the removed copy is not to be erased")
	}
}

// A device restored without knowing the others resets the list: who was there before is removed.
func TestAResetRemovesWhoWasThereBeforeAndSparesWhoCameAfter(t *testing.T) {
	w := newRevokeWorld(t)
	node.MarkLinkedForTest(w.b.rt)
	c := w.another()
	_ = w.list(c)
	time.Sleep(2100 * time.Millisecond) // lists are numbered by the second (one more for a second one in it): the reset comes later
	if err := c.rt.ResetDevices(); err != nil {
		t.Fatal(err)
	}
	reset := w.list(c)
	if reset.ResetSeq() == 0 || reset.ResetSeq() > reset.Env.Seq {
		t.Fatalf("reset_seq %d in a list of %d", reset.ResetSeq(), reset.Env.Seq)
	}
	w.give(w.b, reset.Env.Raw)
	if !w.b.rt.RevokedCopy() {
		t.Fatal("a device from before the reset stayed")
	}
	mustStay(t, c, "its own reset")

	// E is linked after the reset; a list without E that carries the same reset does not remove it
	e := w.another()
	node.MarkLinkedForTest(e.rt)
	if _, err := c.rt.AddLinkedDevice(e.device.Public()); err != nil {
		t.Fatal(err)
	}
	w.hand(c, e)
	if !w.list(e).Contains(e.device.Public()) {
		t.Fatal("E is not listed")
	}
	w.give(e, w.by(c, w.sealed(w.list(c).Env.Seq, nil, reset.ResetSeq(), c.device.Public())))
	_ = w.list(e)
	mustStay(t, e, "an older list with the reset")

	// the same for one that came after the reset in a list of a signer that had not heard of it
	f := w.another()
	node.MarkLinkedForTest(f.rt)
	w.give(f, w.by(c, w.sealed(w.list(e).Env.Seq, nil, 0, c.device.Public(), f.device.Public())))
	_ = w.list(f)
	w.give(f, w.by(c, w.sealed(w.list(f).Env.Seq, nil, reset.ResetSeq(), c.device.Public())))
	_ = w.list(f)
	mustStay(t, f, "a reset from before it came")
}

func TestRemovalsAreNeverForgotten(t *testing.T) {
	w := newRevokeWorld(t)
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); err != nil {
		t.Fatal(err)
	}
	x := w.another()
	// another signer removed X and had not heard of B
	w.give(w.a, w.by(w.a, w.sealed(w.list(w.a).Env.Seq, []keys.AKey{x.device.Public()}, 0, w.a.device.Public(), w.b.device.Public())))
	got := w.list(w.a)
	if !got.IsRevoked(w.b.device.Public()) || !got.IsRevoked(x.device.Public()) || got.Contains(w.b.device.Public()) {
		t.Fatalf("after the merge %d removals, B listed: %v", len(got.Revoked()), got.Contains(w.b.device.Public()))
	}
	if _, err := w.a.rt.AddLinkedDevice(w.b.device.Public()); err == nil {
		t.Fatal("a removed key was linked again")
	}
}

func TestAListOfMoreThan64RemovalsIsNotSigned(t *testing.T) {
	tw, err := identity.NewThrowaway()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tw.Destroy)
	var gone [][]byte
	for len(gone) < 65 {
		d, err := identity.NewDevice()
		if err != nil {
			t.Fatal(err)
		}
		gone = append(gone, d.Public())
		d.Destroy()
	}
	entries := []identity.DeviceEntry{{Key: tw.Device.Public(), Added: time.Now(), Primary: true}}
	until := uint64(time.Now().Add(identity.DeviceListLifetime).Unix())
	raw, err := tw.Account.SealDeviceListWith(100, until, entries, gone[:64], 0)
	if err != nil {
		t.Fatalf("64 removals: %v", err)
	}
	if len(raw) > 2600 {
		t.Fatalf("a list of %d bytes leaves a node card no room", len(raw))
	}
	if _, err := tw.Account.SealDeviceListWith(100, until, entries, gone, 0); err == nil {
		t.Fatal("65 removals were signed")
	}
}
