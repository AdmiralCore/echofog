package app_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// ---- E19-PHONE-FILES-1a: the copies a phone makes to send from live as long as the offer does ----------------------

// outboxFile makes root/sub/name, last written at when.
func outboxFile(t *testing.T, root, sub string, when time.Time) string {
	t.Helper()
	dir := filepath.Join(root, sub)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, "plans.bin")
	if err := os.WriteFile(p, []byte("echofog "+sub), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{p, dir} {
		if err := os.Chtimes(f, when, when); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func there(p string) bool { _, err := os.Lstat(p); return err == nil }

func TestACopyIsKeptWhileItsOfferIsAlive(t *testing.T) {
	a, b := pair(t, app.FileLimits{OfferTTL: 48 * time.Hour})
	ctx := context.Background()
	root := t.TempDir()
	old := a.clk.Now().Add(-30 * time.Hour)
	cancelled := outboxFile(t, root, "one", old)
	waiting := outboxFile(t, root, "two", old)
	served := outboxFile(t, root, "three", old)
	var ids []string
	for _, p := range []string{cancelled, waiting, served} {
		tr, err := a.app.SendFile(ctx, b.hex(), p)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tr.ID)
	}
	if n := a.app.SweepSources(root, time.Hour); n != 0 || !there(cancelled) || !there(waiting) || !there(served) {
		t.Fatalf("a copy of a live offer went: %d removed", n)
	}
	if err := a.app.CancelFile(ids[0]); err != nil {
		t.Fatal(err)
	}
	a.app.FileServed(a.hold.added[2].Offer.FID, b.node)
	a.waitState(ids[2], app.FileDone)
	if n := a.app.SweepSources(root, time.Hour); n != 2 || there(filepath.Dir(cancelled)) || there(filepath.Dir(served)) || !there(waiting) {
		t.Fatalf("after one cancel and one delivery: %d removed, %v %v %v", n, there(cancelled), there(waiting), there(served))
	}
	if !a.state(ids[0]).Cleared || !a.state(ids[2]).Cleared || a.state(ids[1]).Cleared {
		t.Fatalf("the records: %+v %+v %+v", a.state(ids[0]), a.state(ids[1]), a.state(ids[2]))
	}
	a.clk.Advance(49 * time.Hour)
	if n := a.app.SweepSources(root, time.Hour); n != 1 || there(waiting) {
		t.Fatalf("after the offer expired: %d removed", n)
	}
	if got := a.state(ids[1]); got.State != app.FileFailed || got.Error != app.FileErrExpired || !got.Cleared {
		t.Fatalf("the expired offer: %+v", got)
	}
}

// A copy no transfer knows of is one being made right now, or one left by a failure: it goes only when it is old.
func TestACopyNothingKnowsOfGoesWhenItIsOld(t *testing.T) {
	a, _ := pair(t, app.FileLimits{})
	root, outside := t.TempDir(), t.TempDir()
	fresh := outboxFile(t, root, "fresh", a.clk.Now().Add(-time.Minute))
	stale := outboxFile(t, root, "stale", a.clk.Now().Add(-2*time.Hour))
	// still being written: the folder is old, the file is not
	growing := outboxFile(t, root, "growing", a.clk.Now().Add(-2*time.Hour))
	now := a.clk.Now()
	if err := os.Chtimes(growing, now, now); err != nil {
		t.Fatal(err)
	}
	kept := outboxFile(t, outside, "keep", a.clk.Now().Add(-100*time.Hour))
	if n := a.app.SweepSources(root, time.Hour); n != 1 || there(filepath.Dir(stale)) || !there(fresh) || !there(growing) {
		t.Fatalf("%d removed; fresh %v stale %v growing %v", n, there(fresh), there(stale), there(growing))
	}
	// a link in the folder is removed as a link: what it points at stays
	if err := os.Symlink(filepath.Dir(kept), filepath.Join(root, "link")); err != nil {
		t.Skipf("no symlinks here: %v", err)
	}
	a.app.SweepSources(root, -time.Hour)
	if there(filepath.Join(root, "link")) || !there(kept) {
		t.Fatalf("the link %v, its target %v", there(filepath.Join(root, "link")), there(kept))
	}
}

// A file of a space is offered for longer than a file of a contact, and its copy lives as long.
func TestAFileOfASpaceIsOfferedForItsOwnTime(t *testing.T) {
	groupWorldConfig = func(c *app.Config) { c.FileLimits.OfferTTL, c.FileLimits.GroupOfferTTL = time.Hour, 3*time.Hour }
	t.Cleanup(func() { groupWorldConfig = nil })
	w, ns, g := team(t, 2)
	alice := ns[0]
	ctx := context.Background()
	root := t.TempDir()
	p := outboxFile(t, root, "g", w.clk.Now())
	tr, err := alice.app.SendGroupFile(ctx, g, "", "", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = alice.app.CancelFile(tr.ID) })
	w.clk.off.Add(int64(2 * time.Hour))
	if n := alice.app.SweepSources(root, time.Hour); n != 0 || !there(p) {
		t.Fatalf("after two hours: %d removed", n)
	}
	if got, _ := alice.app.GetFileTransfer(tr.ID); got.State != app.FileOffered {
		t.Fatalf("a file of a space ended early: %+v", got)
	}
	w.clk.off.Add(int64(2 * time.Hour))
	if n := alice.app.SweepSources(root, time.Hour); n != 1 || there(p) {
		t.Fatalf("after four hours: %d removed", n)
	}
	got, _ := alice.app.GetFileTransfer(tr.ID)
	if got.State != app.FileFailed || got.Error != app.FileErrExpired || !got.Cleared || got.Group != g {
		t.Fatalf("the card of the author: %+v", got)
	}
}
