package app_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// live is how many shares the holder still has.
func (h *holder) live() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	gone := map[[16]byte]bool{}
	for _, f := range h.removed {
		gone[f] = true
	}
	n := 0
	for _, s := range h.added {
		if !gone[s.Offer.FID] {
			n++
		}
	}
	return n
}

func (n *fileNode) offerFile(to *fileNode, i int) app.Transfer {
	n.t.Helper()
	p, _ := n.file(fmt.Sprintf("f%d.bin", i), 10)
	tr, err := n.app.SendFile(context.Background(), to.hex(), p)
	if err != nil {
		n.t.Fatalf("SendFile %d: %v", i, err)
	}
	n.clk.Advance(time.Second)
	return tr
}

func wantReleased(t *testing.T, n *fileNode, shares int) {
	t.Helper()
	if got := n.hold.live(); got != shares {
		t.Fatalf("%d shares still served, want %d", got, shares)
	}
	if got := n.app.OpenSources(); got != shares {
		t.Fatalf("%d sources still open, want %d", got, shares)
	}
}

func TestAnExpiredOfferIsReleasedWithoutAnybodyAsking(t *testing.T) {
	a, b := pair(t, app.FileLimits{OfferTTL: time.Hour, SweepEvery: 5 * time.Millisecond})
	if err := a.app.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	a.offerFile(b, 0)
	wantReleased(t, a, 1)
	a.clk.Advance(2 * time.Hour)
	// nothing reads the transfers: the app ends the offer itself
	until(t, "the expired offer to be released", func() bool { return a.hold.live() == 0 && a.app.OpenSources() == 0 })
}

func TestDeletingOrBlockingAContactTakesItsOffersBack(t *testing.T) {
	for name, drop := range map[string]func(a, b *fileNode) error{
		"delete": func(a, b *fileNode) error { return a.app.DeleteContact(b.hex()) },
		"block":  func(a, b *fileNode) error { return a.app.Block(b.hex()) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld()
			a, b, c := w.node(t, 11, app.FileLimits{}), w.node(t, 12, app.FileLimits{}), w.node(t, 13, app.FileLimits{})
			a.befriend(b)
			a.befriend(c)
			gone, kept := a.offerFile(b, 0), a.offerFile(c, 1)
			if err := drop(a, b); err != nil {
				t.Fatal(err)
			}
			wantReleased(t, a, 1)
			if got := a.state(gone.ID); got.State != app.FileFailed || got.Error != app.FileErrShare {
				t.Fatalf("the offer to the contact that is gone: %+v", got)
			}
			if got := a.state(kept.ID); got.State != app.FileOffered {
				t.Fatalf("the offer to another contact: %+v", got)
			}
		})
	}
}

func TestLeavingAGroupTakesTheFilesPostedInItBack(t *testing.T) {
	_, ns, g := team(t, 2)
	bob := ns[1]
	sent, err := bob.app.SendGroupAlbum(context.Background(), g, "", "", pictures(t, 3), "три")
	if err != nil || len(sent) != 3 {
		t.Fatalf("SendGroupAlbum: %d %v", len(sent), err)
	}
	if got := bob.app.OpenSources(); got != 3 {
		t.Fatalf("%d sources open, want 3", got)
	}
	if err := bob.app.LeaveGroup(context.Background(), g); err != nil {
		t.Fatalf("LeaveGroup: %v", err)
	}
	if got := bob.app.OpenSources(); got != 0 {
		t.Fatalf("%d sources still open after leaving", got)
	}
}

func TestOffersNobodyAnswersAreBounded(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	first := a.offerFile(b, 0)
	for i := 1; i < 1000; i++ {
		a.offerFile(b, i)
	}
	wantReleased(t, a, 64)
	if got := a.state(first.ID); got.State != app.FileFailed || got.Error != app.FileErrExpired {
		t.Fatalf("the oldest offer: %+v", got)
	}
}

func TestAllOffersTogetherAreBounded(t *testing.T) {
	w := newWorld()
	lim := app.FileLimits{MaxOutOffers: 3, MaxOutPerPeer: 2}
	a, b, c := w.node(t, 11, lim), w.node(t, 12, lim), w.node(t, 13, lim)
	a.befriend(b)
	a.befriend(c)
	b1, b2 := a.offerFile(b, 0), a.offerFile(b, 1)
	b3 := a.offerFile(b, 2) // the third to one contact ends its oldest
	if a.state(b1.ID).State != app.FileFailed || a.state(b2.ID).State != app.FileOffered {
		t.Fatalf("per contact: %+v %+v", a.state(b1.ID), a.state(b2.ID))
	}
	c1 := a.offerFile(c, 3)
	c2 := a.offerFile(c, 4) // the fourth of all ends the oldest of all
	wantReleased(t, a, 3)
	for id, want := range map[string]string{b2.ID: app.FileFailed, b3.ID: app.FileOffered, c1.ID: app.FileOffered, c2.ID: app.FileOffered} {
		if got := a.state(id).State; got != want {
			t.Fatalf("%s is %s, want %s", id[:8], got, want)
		}
	}
}
