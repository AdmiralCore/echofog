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

// publishedLists are the device lists this node gives to the DHT.
func publishedLists(t *testing.T, n *testNode) []*objects.DeviceList {
	t.Helper()
	var out []*objects.DeviceList
	for _, raw := range n.rt.OwnRecords() {
		env, err := objects.Verify(raw, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if env.Label != objects.LabelDevices {
			continue
		}
		dl, err := objects.VerifyDeviceList(raw, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, dl)
	}
	return out
}

// Only the accepted list that holds this device goes to the DHT: a device that was removed, or is not listed yet, would
// otherwise put a list of its own over the account's one.
func TestOnlyAListedDevicePublishesTheList(t *testing.T) {
	oldIdentity, oldSeq := newIdentity, listSeq
	t.Cleanup(func() { newIdentity, listSeq = oldIdentity, oldSeq })
	seeds, err := identity.NewThrowawaySeeds()
	if err != nil {
		t.Fatal(err)
	}
	visible := func(s identity.ThrowawaySeeds, mark string) *testNode {
		newIdentity = func() (*identity.Throwaway, error) { return identity.ThrowawayFromSeeds(s) }
		listSeq = 1
		return newTestNodeFull(t, cards.Visible, true, nil, nil, nil, func(c *node.Config) {
			if mark != "" {
				if err := c.Store.Store(node.PublishNamespace).Put([]byte(mark), []byte{1}); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
	other := func() identity.ThrowawaySeeds {
		s, err := identity.NewThrowawaySeeds()
		if err != nil {
			t.Fatal(err)
		}
		s.Account = seeds.Account
		return s
	}
	a := visible(seeds, "")
	b := visible(other(), node.LinkedKey)
	unlisted := visible(other(), node.RestoredKey)
	w := &revokeWorld{t: t, a: a, b: b, seeds: seeds}

	silent := func(n *testNode, why string) {
		t.Helper()
		if got := publishedLists(t, n); len(got) != 0 {
			t.Errorf("%s publishes a list (by %x, %d devices)", why, got[0].By(), len(got[0].Devices()))
		}
		own, err := node.CurrentDeviceListForTest(n.rt)
		if err != nil {
			t.Fatal(err)
		}
		if err := n.rt.PublishOwn(own); !errors.Is(err, node.ErrNotOwnRecord) {
			t.Errorf("%s: PublishOwn of its own list: %v", why, err)
		}
	}
	silent(unlisted, "a device that was never listed")

	if _, err := a.rt.AddLinkedDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	w.hand(a, b)
	for _, n := range []*testNode{a, b} {
		got := publishedLists(t, n)
		if len(got) != 1 || !bytes.Equal(got[0].Env.Raw, w.list(n).Env.Raw) {
			t.Fatalf("a listed device publishes %d lists", len(got))
		}
	}
	w.hand(a, unlisted)
	silent(unlisted, "a device the account's list does not hold")

	if err := a.rt.RevokeDevice(b.device.Public()); err != nil {
		t.Fatal(err)
	}
	w.hand(a, b)
	silent(b, "a removed device")
}

// A takeover numbered below the list held replaces it; the old list does not come back; and the new primary device
// numbers its next list above everything it has seen.
func TestATakeoverBelowTheNumberHeld(t *testing.T) {
	w := newRevokeWorld(t)
	held := w.list(w.a)
	c := w.another(node.RestoredKey)
	takeover := w.sign(forged{by: c, seq: held.Env.Seq - 4, takeover: true, devices: []keys.AKey{c.device.Public()}})
	w.give(w.b, takeover)
	if got := w.list(w.b); !bytes.Equal(got.Env.Raw, takeover) {
		t.Fatalf("the takeover was not taken: %d/%d", got.Env.Seq, got.ResetSeq())
	}
	w.refuse(w.b, held.Env.Raw, "the list from before the takeover")
	if got := w.list(w.b); !bytes.Equal(got.Env.Raw, takeover) {
		t.Fatalf("the old list came back: %d/%d", got.Env.Seq, got.ResetSeq())
	}
	w.give(c, takeover)
	w.refuse(c, held.Env.Raw, "the list from before the takeover, at the new primary device")
	next := w.list(c)
	if next.Env.Seq <= held.Env.Seq || next.ResetSeq() != held.Env.Seq-4 || !bytes.Equal(next.Primary(), c.device.Public()) {
		t.Fatalf("the new primary device: %d/%d after having seen %d", next.Env.Seq, next.ResetSeq(), held.Env.Seq)
	}
	w.hand(c, w.b)
	if got := w.list(w.b); !bytes.Equal(got.Env.Raw, next.Env.Raw) {
		t.Fatalf("the next list was not taken: %d/%d", got.Env.Seq, got.ResetSeq())
	}
}

// A handover counts only when it is made by the primary device the reader knows.
func TestAHandoverNotFromThePrimaryDeviceIsRefused(t *testing.T) {
	w := newRevokeWorld(t)
	seq := w.list(w.a).Env.Seq
	x, y := w.another(node.RestoredKey), w.another(node.RestoredKey)
	pretended, err := objects.VerifyDeviceList(w.sign(forged{by: x, seq: seq + 10, devices: []keys.AKey{x.device.Public()}}), time.Now())
	if err != nil {
		t.Fatal(err)
	}
	handed := w.sign(forged{by: x, known: pretended, seq: seq + 20, devices: []keys.AKey{y.device.Public(), x.device.Public()}})
	w.refuse(w.b, handed, "a handover by a device that is not the primary one")
}
