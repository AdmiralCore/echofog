package node_test

import (
	"context"
	"errors"
	"net/netip"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/node/cards"
)

// Without a public address, an open port, a confirmation from outside or the word that the computer
// stays on, the role is not offered.
func TestTheVolunteerRoleIsOfferedOnlyAfterTheWholeSelfCheck(t *testing.T) {
	t.Parallel()
	yes := func(context.Context) error { return nil }
	good := node.SelfCheckInput{Public: netip.MustParseAddr("203.0.114.7"), PortOpen: true, Outside: yes, AlwaysOn: true}
	if res := node.SelfCheck(context.Background(), good); !res.Offer || len(res.Failed) != 0 {
		t.Fatalf("all passed: %+v", res)
	}
	for name, c := range map[string]struct {
		change func(*node.SelfCheckInput)
		failed []string
	}{
		"no address":      {func(i *node.SelfCheckInput) { i.Public = netip.Addr{} }, []string{node.CheckPublicIP}},
		"private address": {func(i *node.SelfCheckInput) { i.Public = netip.MustParseAddr("192.168.1.4") }, []string{node.CheckPublicIP}},
		"carrier NAT":     {func(i *node.SelfCheckInput) { i.Public = netip.MustParseAddr("100.72.0.9") }, []string{node.CheckPublicIP}},
		"port closed":     {func(i *node.SelfCheckInput) { i.PortOpen = false }, []string{node.CheckPort}},
		"nobody confirms": {func(i *node.SelfCheckInput) { i.Outside = nil }, []string{node.CheckOutside}},
		"not reached": {func(i *node.SelfCheckInput) {
			i.Outside = func(context.Context) error { return errors.New("no answer") }
		}, []string{node.CheckOutside}},
		"not always on": {func(i *node.SelfCheckInput) { i.AlwaysOn = false }, []string{node.CheckAlwaysOn}},
	} {
		in := good
		c.change(&in)
		res := node.SelfCheck(context.Background(), in)
		if res.Offer || !slices.Equal(res.Failed, c.failed) {
			t.Errorf("%s: %+v", name, res)
		}
	}
}

type volunteerWorld struct {
	now   time.Time
	found []node.AnchorCandidate
	dead  map[[32]byte]bool
}

func (w *volunteerWorld) book(t *testing.T) func() *node.VolunteerBook {
	t.Helper()
	tn := newTestNode(t, cards.Hidden, false, nil, nil)
	kv := tn.store.Store("v2/test/volunteers")
	return func() *node.VolunteerBook {
		return node.NewVolunteerBook(node.VolunteerBookConfig{KV: kv,
			Now:   func() time.Time { return w.now },
			Found: func() []node.AnchorCandidate { return w.found },
			Alive: func(_ context.Context, id [32]byte) bool { return !w.dead[id] },
		})
	}
}

// live runs the rounds of the book for d.
func (w *volunteerWorld) live(b *node.VolunteerBook, d time.Duration) {
	for end := w.now.Add(d); w.now.Before(end); {
		w.now = w.now.Add(node.VolunteerCheckEvery)
		b.Check(context.Background())
	}
}

func ids(cs []node.AnchorCandidate) (out [][32]byte) {
	for _, c := range cs {
		out = append(out, c.ID)
	}
	return out
}

// A volunteer is chosen from only after a week of its record, and while it answered at least 95 of a
// hundred of the checks this node made itself; a restart forgets neither.
func TestAVolunteerServesItsProbationFirst(t *testing.T) {
	t.Parallel()
	w := &volunteerWorld{now: time.Unix(1793664000, 0), dead: map[[32]byte]bool{}}
	w.found = []node.AnchorCandidate{{ID: anchorID(1)}, {ID: anchorID(2)}}
	open := w.book(t)
	b := open()
	b.Check(context.Background())
	w.dead[anchorID(2)] = true
	w.live(b, 12*time.Hour) // 24 of the checks of the second fail
	delete(w.dead, anchorID(2))
	w.live(b, 6*24*time.Hour+11*time.Hour)
	if got := b.Pool(); len(got) != 0 {
		t.Fatalf("younger than a week: %d chosen from", len(got))
	}
	b = open() // a restart
	w.live(b, 2*time.Hour)
	if got := ids(b.Pool()); !slices.Equal(got, [][32]byte{anchorID(1)}) {
		t.Fatalf("after a week: %x", got)
	}
	if !b.Pool()[0].Volunteer {
		t.Fatal("not marked as a volunteer")
	}
	// an old record this node has hardly watched is not enough
	w.found = []node.AnchorCandidate{{ID: anchorID(3)}}
	b.Check(context.Background())
	w.now = w.now.Add(8 * 24 * time.Hour)
	b.Check(context.Background())
	if got := b.Pool(); len(got) != 0 {
		t.Fatalf("two checks in a week: %d chosen from", len(got))
	}
}

func volunteer(b byte, owner, asn, net string) node.AnchorCandidate {
	return node.AnchorCandidate{ID: anchorID(b), Volunteer: true, Owner: owner, Provider: asn, Net24: net}
}

// Of the two anchors never two of one owner, provider or /24 when a volunteer is one of them, even
// when that leaves one anchor.
func TestAVolunteerSharesNoOwnerProviderOrNetworkWithTheOtherAnchor(t *testing.T) {
	t.Parallel()
	ours := node.AnchorCandidate{ID: anchorID(100), Owner: "us", Provider: "as1", Net24: "203.0.114.0/24"}
	for name, v := range map[string]node.AnchorCandidate{
		"network":  volunteer(1, "x", "as2", "203.0.114.0/24"),
		"provider": volunteer(1, "x", "as1", "198.18.0.0/24"),
		"owner":    volunteer(1, "us", "as2", "198.18.0.0/24"),
	} {
		w := &anchorWorld{now: time.Unix(1793664000, 0), pool: []node.AnchorCandidate{ours}, vols: []node.AnchorCandidate{v}}
		if got := w.chooser(1).Choose(); !slices.Equal(got, [][32]byte{ours.ID}) {
			t.Errorf("one %s: %x", name, got)
		}
	}
	w := &anchorWorld{now: time.Unix(1793664000, 0)}
	w.vols = []node.AnchorCandidate{volunteer(1, "x", "", "198.18.0.0/24"), volunteer(2, "y", "", "198.18.0.0/24")}
	c := w.chooser(1)
	c.Choose()
	w.now = w.now.Add(31 * time.Minute) // none of ours for half an hour: two volunteers may be chosen
	if got := c.Choose(); len(got) != 1 {
		t.Fatalf("two candidates of one /24: %x", got)
	}
}

// Two volunteers only while our anchors have been out of reach for half an hour; one of ours takes
// its place back as soon as it answers.
func TestTwoVolunteersOnlyWhileOursAreGone(t *testing.T) {
	t.Parallel()
	ours := node.AnchorCandidate{ID: anchorID(100), Provider: "as1"}
	w := &anchorWorld{now: time.Unix(1793664000, 0), pool: []node.AnchorCandidate{ours},
		vols: []node.AnchorCandidate{volunteer(1, "x", "as2", "a"), volunteer(2, "y", "as3", "b")}}
	c := w.chooser(1)
	two := func(got [][32]byte) bool { return len(got) == 2 && !slices.Contains(got, ours.ID) }
	first := c.Choose()
	if len(first) != 2 || !slices.Contains(first, ours.ID) {
		t.Fatalf("ours alive: %x", first)
	}
	w.now = w.now.Add(2 * time.Hour)
	if got := c.Choose(); !slices.Equal(got, first) {
		t.Fatalf("ours alive, hours later: %x", got)
	}
	c.Report(ours.ID, false)
	w.now = w.now.Add(29 * time.Minute)
	c.Report(ours.ID, false)
	if got := c.Choose(); two(got) {
		t.Fatalf("two volunteers after 29 minutes: %x", got)
	}
	w.now = w.now.Add(2 * time.Minute)
	if got := c.Choose(); !two(got) {
		t.Fatalf("ours gone for 31 minutes: %x", got)
	}
	c.Report(ours.ID, true)
	if got := c.Choose(); len(got) != 2 || !slices.Contains(got, ours.ID) {
		t.Fatalf("ours is back: %x", got)
	}
}

// With two volunteers chosen nothing polls ours: the rounds of the book ask them, so the node learns
// that they are back.
func TestTheRoundsOfTheBookAskOursToo(t *testing.T) {
	t.Parallel()
	told := map[[32]byte]bool{}
	b := node.NewVolunteerBook(node.VolunteerBookConfig{
		Now:    func() time.Time { return time.Unix(1793664000, 0) },
		Found:  func() []node.AnchorCandidate { return nil },
		Ours:   func() [][32]byte { return [][32]byte{anchorID(100), anchorID(101)} },
		Alive:  func(_ context.Context, id [32]byte) bool { return id == anchorID(100) },
		Report: func(id [32]byte, ok bool) { told[id] = ok },
	})
	b.Check(context.Background())
	if len(told) != 2 || !told[anchorID(100)] || told[anchorID(101)] {
		t.Fatalf("%v", told)
	}
}
