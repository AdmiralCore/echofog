package app_test

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	"github.com/echofog/echofog-core/internal/v2/files"
)

// transient is a source that holds its file only while it is fetched (files.Transient).
type transient interface {
	Acquire() error
	Release()
}

func shareOf(t *testing.T, n *fileNode, tr app.Transfer) files.Share {
	t.Helper()
	var fid [16]byte
	_, _ = hex.Decode(fid[:], []byte(tr.ID))
	sh, ok := n.hold.share(fid)
	if !ok {
		t.Fatal("not shared")
	}
	return sh
}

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

// wantServed: the holder serves so many offers, and not one of their files is open.
func wantServed(t *testing.T, n *fileNode, shares int) {
	t.Helper()
	if got := n.hold.live(); got != shares {
		t.Fatalf("%d shares served, want %d", got, shares)
	}
	if got := n.app.OpenSources(); got != 0 {
		t.Fatalf("%d sources open with nobody fetching", got)
	}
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
			wantServed(t, a, 1)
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
	if err := bob.app.LeaveGroup(context.Background(), g); err != nil {
		t.Fatalf("LeaveGroup: %v", err)
	}
	for _, tr := range sent {
		if got, err := bob.app.GetFileTransfer(tr.ID); err != nil || got.State != app.FileFailed {
			t.Fatalf("a file posted in the group that was left: %+v %v", got, err)
		}
	}
}

func TestOffersNobodyAnswersAreBounded(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	first := a.offerFile(b, 0)
	for i := 1; i < 1000; i++ {
		a.offerFile(b, i)
	}
	wantServed(t, a, 64)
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
	wantServed(t, a, 3)
	for id, want := range map[string]string{b2.ID: app.FileFailed, b3.ID: app.FileOffered, c1.ID: app.FileOffered, c2.ID: app.FileOffered} {
		if got := a.state(id).State; got != want {
			t.Fatalf("%s is %s, want %s", id[:8], got, want)
		}
	}
}

func TestTheFileIsOpenOnlyWhileItIsFetched(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	tr := a.offerFile(b, 0)
	src, ok := shareOf(t, a, tr).Source.(transient)
	if !ok {
		t.Fatal("the source of an offer holds its file all along")
	}
	for i := 0; i < 2; i++ { // two fetches at once hold one descriptor
		if err := src.Acquire(); err != nil {
			t.Fatal(err)
		}
		if got := a.app.OpenSources(); got != 1 {
			t.Fatalf("%d sources open during a transfer, want 1", got)
		}
	}
	src.Release()
	if got := a.app.OpenSources(); got != 1 {
		t.Fatalf("%d sources open while one transfer still runs, want 1", got)
	}
	src.Release()
	if got := a.app.OpenSources(); got != 0 {
		t.Fatalf("%d sources open after the transfers, want 0", got)
	}
}

func TestAFileThatChangedOrWentIsNotServed(t *testing.T) {
	for name, c := range map[string]struct {
		do   func(t *testing.T, path string)
		want string
	}{
		"other bytes": {func(t *testing.T, p string) { write(t, p, []byte("ABCDEFGHIJ")) }, app.FileErrSourceChanged},
		"other size":  {func(t *testing.T, p string) { write(t, p, []byte("short")) }, app.FileErrSourceChanged},
		"gone": {func(t *testing.T, p string) {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}, app.FileErrSourceMissing},
	} {
		t.Run(name, func(t *testing.T) {
			a, b := pair(t, app.FileLimits{})
			tr := a.offerFile(b, 0)
			sh := shareOf(t, a, tr)
			c.do(t, tr.Path)
			if _, err := sh.Source.ReadAt(make([]byte, 10), 0); err == nil {
				t.Fatal("served what is not the offered file")
			}
			if got := a.state(tr.ID); got.State != app.FileFailed || got.Error != c.want {
				t.Fatalf("%+v, want %s", got, c.want)
			}
			wantServed(t, a, 0)
		})
	}
}

func write(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
