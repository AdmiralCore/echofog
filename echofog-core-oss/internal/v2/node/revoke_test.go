package node_test

import (
	"bytes"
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
	w := &revokeWorld{t: t, seeds: seeds}
	newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(seeds) }
	listSeq = 1
	w.a = newTestNodeFull(t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {})
	w.b = w.linked()
	return w
}

// another is one more device of the account of w, with the mark ("" none) in its profile, listed nowhere.
func (w *revokeWorld) another(mark string) *testNode {
	w.t.Helper()
	s, err := identity.NewThrowawaySeeds()
	if err != nil {
		w.t.Fatal(err)
	}
	s.Account = w.seeds.Account
	newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
	listSeq = 1
	return newTestNodeFull(w.t, cards.Hidden, false, nil, nil, nil, func(c *node.Config) {
		if mark != "" {
			if err := c.Store.Store(node.PublishNamespace).Put([]byte(mark), []byte{1}); err != nil {
				w.t.Fatal(err)
			}
		}
	})
}

// linked is one more device that A links.
func (w *revokeWorld) linked() *testNode {
	w.t.Helper()
	n := w.another(node.LinkedKey)
	if _, err := w.a.rt.AddLinkedDevice(n.device.Public()); err != nil {
		w.t.Fatal(err)
	}
	w.hand(w.a, n)
	if r := n.rt.DeviceRole(); !r.Listed || r.Writer {
		w.t.Fatalf("the linked device: %+v", r)
	}
	return n
}

// list is the accepted list of the account at n; nil: none.
func (w *revokeWorld) list(n *testNode) *objects.DeviceList {
	w.t.Helper()
	dl, err := node.AccountListForTest(n.rt)
	if err != nil {
		w.t.Fatal(err)
	}
	return dl
}

func (w *revokeWorld) hand(from, to *testNode) {
	w.t.Helper()
	w.give(to, w.list(from).Env.Raw)
}

func (w *revokeWorld) give(n *testNode, raw []byte) {
	w.t.Helper()
	if err := n.rt.AddOwnDeviceListForTest(raw); err != nil {
		w.t.Fatal(err)
	}
}

// refuse hands n a list it must not take.
func (w *revokeWorld) refuse(n *testNode, raw []byte, why string) {
	w.t.Helper()
	before := w.list(n)
	if err := n.rt.AddOwnDeviceListForTest(raw); !errors.Is(err, objects.ErrListRefused) {
		w.t.Errorf("%s: %v", why, err)
	}
	if after := w.list(n); (before == nil) != (after == nil) || before != nil && after.Env.Seq < before.Env.Seq {
		w.t.Errorf("%s changed the list", why)
	} else if before != nil && !bytes.Equal(after.Primary(), before.Primary()) {
		w.t.Errorf("%s changed the primary device", why)
	}
	mustStay(w.t, n, why)
}

// forged is a list of the account made outside the nodes and signed by the device of "by", which holds known (nil:
// none). The first of devices is the primary one; takeover makes it the list of a takeover.
type forged struct {
	by       *testNode
	known    *objects.DeviceList
	seq      uint64
	life     time.Duration
	takeover bool
	removed  []keys.AKey
	devices  []keys.AKey
}

func (w *revokeWorld) sign(f forged) []byte {
	w.t.Helper()
	tw, err := identity.ThrowawayFromSeeds(w.seeds)
	if err != nil {
		w.t.Fatal(err)
	}
	if f.seq == 0 {
		f.seq = f.known.Env.Seq + 10
	}
	if f.life == 0 {
		f.life = identity.DeviceListLifetime
	}
	var entries []identity.DeviceEntry
	for i, k := range f.devices {
		e := identity.DeviceEntry{Key: k, Added: time.Now(), Primary: i == 0}
		if f.known != nil {
			for _, d := range f.known.Devices() {
				if bytes.Equal(d.GetKey(), k) {
					e.Lane = d.GetLane()
				}
			}
		}
		entries = append(entries, e)
	}
	var gone [][]byte
	for _, k := range f.removed {
		gone = append(gone, k)
	}
	var reset uint64
	if f.known != nil {
		reset = f.known.ResetSeq()
	}
	if f.takeover {
		reset = f.seq
	}
	draft, err := tw.Account.SealDeviceListWith(f.seq, uint64(time.Now().Add(f.life).Unix()), entries, gone, reset)
	if err != nil {
		w.t.Fatal(err)
	}
	raw, err := tw.Account.SignDeviceList(draft, f.known, f.by.device)
	if err != nil {
		w.t.Fatal(err)
	}
	return raw
}

func mustStay(t *testing.T, n *testNode, why string) {
	t.Helper()
	if n.rt.Revoked() || n.rt.RevokedCopy() {
		t.Errorf("%s removed the device", why)
	}
}

func TestTheMainDeviceRevokesALostOne(t *testing.T) {
	w := newRevokeWorld(t)
	before := w.list(w.a)
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); err != nil {
		t.Fatal(err)
	}
	after := w.list(w.a)
	if after.Env.Seq <= before.Env.Seq || after.Contains(w.b.device.Public()) || !after.IsRevoked(w.b.device.Public()) {
		t.Fatalf("seq %d after %d, B listed: %v", after.Env.Seq, before.Env.Seq, after.Contains(w.b.device.Public()))
	}
	if w.a.rt.Revoked() || w.b.rt.Revoked() {
		t.Fatal("revoked before the list arrived, or the wrong device")
	}
	if err := w.a.rt.RevokeDevice(w.b.device.Public()); err != nil {
		t.Fatalf("a second time: %v", err)
	}
	if _, err := w.a.rt.AddLinkedDevice(w.b.device.Public()); err == nil {
		t.Fatal("a removed key was linked again")
	}

	// B comes online and meets the new list: it does not put itself back, writes nothing and is to be erased
	w.hand(w.a, w.b)
	if got := w.list(w.b); got.Env.Seq != after.Env.Seq {
		t.Fatalf("the revoked device signed itself back (seq %d, not %d)", got.Env.Seq, after.Env.Seq)
	}
	if !w.b.rt.Revoked() || !w.b.rt.RevokedCopy() {
		t.Fatal("the revoked copy is not to be erased")
	}
	if r := w.b.rt.DeviceRole(); r.Writer || r.Primary || r.Listed {
		t.Fatalf("the revoked device: %+v", r)
	}
	if err := w.b.rt.MakeDevicePrimary(); !errors.Is(err, node.ErrRevoked) {
		t.Fatalf("a revoked device took the role: %v", err)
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
