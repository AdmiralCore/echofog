package node_test

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

func (w *anchorWorld) kept(t *testing.T) func() *node.AnchorChooser {
	t.Helper()
	tn := newTestNode(t, cards.Hidden, false, nil, nil)
	var kv store.KV = tn.store.Store("v2/test/anchors")
	return func() *node.AnchorChooser {
		return node.NewAnchorChooser(node.AnchorChooserConfig{Account: anchorID(1), KV: kv,
			Pool: func() []node.AnchorCandidate { return w.pool }, Now: func() time.Time { return w.now }})
	}
}

// After a restart the relays connect one by one: the kept anchors count as named for half an hour, so
// the choice and its preferred anchor stay.
func TestTheChoiceStaysOverARestartWhileTheAnchorsComeBack(t *testing.T) {
	t.Parallel()
	w := newAnchorWorld(5, each)
	open := w.kept(t)
	first := open().Choose()
	all := slices.Clone(w.pool)
	byID := func(id [32]byte) node.AnchorCandidate {
		return all[slices.IndexFunc(all, func(a node.AnchorCandidate) bool { return a.ID == id })]
	}
	other := all[slices.IndexFunc(all, func(a node.AnchorCandidate) bool { return !slices.Contains(first, a.ID) })]
	for _, start := range []node.AnchorCandidate{other, byID(first[1])} {
		w.now = w.now.Add(time.Hour)
		c := open() // a restart
		w.pool = []node.AnchorCandidate{start}
		if got := c.Choose(); !slices.Equal(got, first) {
			t.Fatalf("one relay connected: %x, the choice was %x", got, first)
		}
		w.now = w.now.Add(10 * time.Second)
		w.pool = all
		if got := c.Choose(); !slices.Equal(got, first) {
			t.Fatalf("all connected: %x, the choice was %x", got, first)
		}
	}
	c := open()
	w.pool = slices.DeleteFunc(slices.Clone(all), func(a node.AnchorCandidate) bool { return a.ID == first[0] })
	c.Choose()
	w.now = w.now.Add(31 * time.Minute)
	if got := c.Choose(); len(got) != 2 || slices.Contains(got, first[0]) {
		t.Fatalf("an anchor never named since the start stays: %x", got)
	}
}

// A kept pair is held to the rules too: not two volunteers, and not one provider while there is another.
func TestAKeptPairIsHeldToTheRulesOfAChoice(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		mark func(*node.AnchorCandidate)
	}{
		{"both voluntary", func(a *node.AnchorCandidate) { a.Volunteer = true }},
		{"both of one provider", func(a *node.AnchorCandidate) { a.Provider = "one" }},
	} {
		w := newAnchorWorld(5, each)
		c := w.chooser(1)
		first := c.Choose()
		for i := range w.pool {
			w.pool[i].Provider = "other"
			if slices.Contains(first, w.pool[i].ID) {
				w.pool[i].Provider = ""
				tc.mark(&w.pool[i])
			}
		}
		got := c.Choose()
		if len(got) != 2 || got[0] != first[0] || slices.Contains(first, got[1]) {
			t.Fatalf("%s: %x after %x", tc.name, got, first)
		}
	}
}

// The anchors of the signed list reach the choice of a node: their cards are fetched at the addresses
// of the list and only the card the list names is taken.
func TestAnAnchorOfTheSignedListIsFetchedAndChosen(t *testing.T) {
	w := newMailboxWorld(t)
	rcpt := newTestNodeWith(t, cards.Hidden, false, nil, nil, func(c *node.Config) {
		c.Chat = true
		c.MailboxRelays = func() [][32]byte { return nil }
		c.MailboxWait = time.Second
	})
	var dials atomic.Int32
	node.SetAnchorDialHook(rcpt.rt, func(node.BootstrapTarget) node.DialOpt {
		pair := memcarrier.NewQUIC()
		w.qM.push(pair.Server)
		dials.Add(1)
		return node.DialOpt{Carrier: pair.Client}
	})
	rcpt.start(t)
	node.SetMailboxClientOpts(rcpt.rt, w.dialOpts(t))
	mc := w.m.publicCard(t)
	entry := node.SignedAnchor{Node: mc.NodeID, Operator: "echofog", ASN: 64500, Addrs: []node.BootstrapTarget{testTarget(nil)}}
	wrong := entry
	wrong.HS[0] = 1
	if ok, err := rcpt.rt.ApplyAnchorList(4, []node.SignedAnchor{wrong}); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	anchorsSoon(t, "the address of the list is dialed", func() bool { return dials.Load() > 0 })
	time.Sleep(500 * time.Millisecond)
	if rcpt.rt.Cards().Peer(w.m.id.DeviceID) != nil || len(node.AnchorPool(rcpt.rt)) != 0 {
		t.Fatal("a card with another handshake key than the listed one was taken")
	}
	copy(entry.HS[:], mc.HsKey.Key())
	if ok, err := rcpt.rt.ApplyAnchorList(5, []node.SignedAnchor{entry}); err != nil || !ok {
		t.Fatalf("apply: %v %v", ok, err)
	}
	anchorsSoon(t, "the listed anchor is a candidate", func() bool { return len(node.AnchorPool(rcpt.rt)) == 1 })
	if p := node.AnchorPool(rcpt.rt)[0]; p.ID != [32]byte(w.m.id.DeviceID) || p.Provider != "as64500" || p.Volunteer {
		t.Fatalf("%+v", p)
	}
	if err := node.MailboxReceiverTick(rcpt.rt, context.Background()); err != nil {
		t.Fatal(err)
	}
	if a := rcpt.rt.MailAnchors(); len(a) != 1 || a[0].Node != mc.NodeID || a[0].Operator != objects.OperatorOurs {
		t.Fatalf("%+v", a)
	}
	for _, seq := range []uint64{5, 3} {
		if ok, err := rcpt.rt.ApplyAnchorList(seq, nil); err != nil || ok {
			t.Fatalf("seq %d applied over 5: %v", seq, err)
		}
	}
	if !node.ListedAnchor(rcpt.rt, mc.NodeID) {
		t.Fatal("an older list replaced the newer one")
	}
}

func anchorsSoon(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("not in time: " + what)
		}
	}
}
