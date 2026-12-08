package node_test

import (
	"crypto/sha256"
	"slices"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
)

func anchorID(b byte) [32]byte { return sha256.Sum256([]byte{b}) }

type anchorWorld struct {
	now        time.Time
	pool, vols []node.AnchorCandidate
}

func (w *anchorWorld) chooser(account byte) *node.AnchorChooser {
	return node.NewAnchorChooser(node.AnchorChooserConfig{
		Account:    anchorID(account),
		Pool:       func() []node.AnchorCandidate { return w.pool },
		Volunteers: func() []node.AnchorCandidate { return w.vols },
		Now:        func() time.Time { return w.now },
	})
}

func newAnchorWorld(n int, provider func(int) string) *anchorWorld {
	w := &anchorWorld{now: time.Unix(1793664000, 0)}
	for i := range n {
		w.pool = append(w.pool, node.AnchorCandidate{ID: anchorID(byte(100 + i)), Provider: provider(i)})
	}
	return w
}

func each(int) string { return "" }

func TestTheChoiceOfAnchorsIsDeterminedByTheAccount(t *testing.T) {
	t.Parallel()
	w := newAnchorWorld(8, each)
	a := w.chooser(1).Choose()
	if len(a) != 2 || a[0] == a[1] {
		t.Fatalf("%x", a)
	}
	slices.Reverse(w.pool)
	if b := w.chooser(1).Choose(); !slices.Equal(a, b) {
		t.Fatalf("the order of the list changed the choice: %x %x", a, b)
	}
	other := false
	for account := byte(2); account < 20; account++ {
		other = other || !slices.Equal(a, w.chooser(account).Choose())
	}
	if !other {
		t.Fatal("every account chose the same anchors")
	}
}

func TestAnchorsAreOfDifferentProvidersAndOneVolunteerAtMost(t *testing.T) {
	t.Parallel()
	provider := map[[32]byte]string{}
	w := newAnchorWorld(6, func(i int) string { return []string{"a", "b"}[i/3] })
	for _, c := range w.pool {
		provider[c.ID] = c.Provider
	}
	for account := range byte(30) {
		got := w.chooser(account).Choose()
		if len(got) != 2 || provider[got[0]] == provider[got[1]] {
			t.Fatalf("account %d: providers %q %q", account, provider[got[0]], provider[got[1]])
		}
	}
	w = newAnchorWorld(1, each)
	volunteer := map[[32]byte]bool{}
	for i := range 6 {
		c := node.AnchorCandidate{ID: anchorID(byte(200 + i)), Volunteer: true}
		volunteer[c.ID] = true
		w.vols = append(w.vols, c)
	}
	for account := range byte(30) {
		got := w.chooser(account).Choose()
		if len(got) != 2 || volunteer[got[0]] && volunteer[got[1]] {
			t.Fatalf("account %d: two voluntary anchors", account)
		}
	}
	w.pool = nil
	if got := w.chooser(1).Choose(); len(got) != 1 {
		t.Fatalf("only voluntary anchors: %d chosen", len(got))
	}
	// one provider is better than one anchor
	w = newAnchorWorld(3, func(int) string { return "a" })
	if got := w.chooser(1).Choose(); len(got) != 2 {
		t.Fatalf("one provider: %d chosen", len(got))
	}
}

func TestAnAnchorIsReplacedOnlyAfterHalfAnHourOutOfReach(t *testing.T) {
	t.Parallel()
	w := newAnchorWorld(5, each)
	c := w.chooser(1)
	first := c.Choose()
	c.Report(first[0], false)
	w.now = w.now.Add(29 * time.Minute)
	c.Report(first[0], false)
	if got := c.Choose(); !slices.Equal(got, first) {
		t.Fatalf("replaced after 29 minutes: %x %x", first, got)
	}
	c.Report(first[0], true)
	c.Report(first[0], false) // out of reach again: the time starts over
	w.now = w.now.Add(29 * time.Minute)
	if got := c.Choose(); !slices.Equal(got, first) {
		t.Fatal("the time did not start over")
	}
	w.now = w.now.Add(2 * time.Minute)
	second := c.Choose()
	if len(second) != 2 || slices.Contains(second, first[0]) || !slices.Contains(second, first[1]) {
		t.Fatalf("after 31 minutes: %x %x", first, second)
	}
	// it is back: the new choice stays
	c.Report(first[0], true)
	if got := c.Choose(); !slices.Equal(got, second) {
		t.Fatal("the choice went back")
	}
	// out of the list: replaced at once
	w.pool = slices.DeleteFunc(w.pool, func(a node.AnchorCandidate) bool { return a.ID == first[1] })
	if got := c.Choose(); len(got) != 2 || slices.Contains(got, first[1]) {
		t.Fatalf("an anchor that left the list stays: %x", got)
	}
}
