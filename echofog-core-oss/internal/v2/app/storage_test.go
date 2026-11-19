package app_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// receive sends a file of size bytes from a to b, b accepts it and it is done.
func receive(t *testing.T, a, b *fileNode, name string, size int) app.Transfer {
	t.Helper()
	p, _ := a.file(name, size)
	tr, err := a.app.SendFile(context.Background(), b.hex(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := offerTo(t, a, b); err != nil {
		t.Fatal(err)
	}
	if _, err := b.app.AcceptFile(tr.ID); err != nil {
		t.Fatal(err)
	}
	return b.waitState(tr.ID, app.FileDone)
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func writeSized(t *testing.T, path string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, make([]byte, n), 0o600); err != nil {
		t.Fatal(err)
	}
}

// The screen adds up what the app keeps: media by chat, history, the database, the logs.
func TestStorageUsageAddsUpWhatIsKept(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	hist, db, logs := t.TempDir(), t.TempDir(), t.TempDir()
	writeSized(t, filepath.Join(hist, "x", "000.sst"), 4000)
	writeSized(t, filepath.Join(hist, "MANIFEST"), 100)
	writeSized(t, filepath.Join(db, "000.vlog"), 7000)
	writeSized(t, filepath.Join(logs, "node.log"), 300)
	b.storage = []app.StorageDir{{Kind: app.StorageHistory, Path: hist}, {Kind: app.StorageDB, Path: db}, {Kind: app.StorageLogs, Path: logs}}
	b.restart()
	receive(t, a, b, "one.bin", 1000)
	receive(t, a, b, "two.bin", 3000)

	u, err := b.app.StorageUsage()
	if err != nil {
		t.Fatal(err)
	}
	if u.Media != 4000 || u.MediaFiles != 2 || u.History != 4100 || u.DB != 7000 || u.Logs != 300 {
		t.Fatalf("usage %+v", u)
	}
	if u.Total != 4000+4100+7000+300 {
		t.Fatalf("total %d", u.Total)
	}
	if len(u.Chats) != 1 || u.Chats[0].Ref.Kind != app.KindDM || u.Chats[0].Ref.ID != a.hex() || u.Chats[0].Bytes != 4000 || u.Chats[0].Files != 2 {
		t.Fatalf("chats %+v", u.Chats)
	}
	if u.DownloadDir != b.dir {
		t.Fatalf("download dir %q, want %q", u.DownloadDir, b.dir)
	}
	if u.MediaLimit != app.DefaultMediaLimit || app.DefaultMediaLimit != 2<<30 {
		t.Fatalf("limit %d, want 2 GiB by default", u.MediaLimit)
	}
}

// The list of chats is the ten with the most media.
func TestStorageUsageListsTheTenBiggestChats(t *testing.T) {
	w := newWorld()
	b := w.node(t, 30, app.FileLimits{})
	var senders []*fileNode
	for i := 0; i < 12; i++ {
		s := w.node(t, byte(40+i), app.FileLimits{})
		s.befriend(b)
		b.befriend(s)
		senders = append(senders, s)
	}
	for i, s := range senders {
		receive(t, s, b, "f.bin", 100*(i+1))
	}
	u, err := b.app.StorageUsage()
	if err != nil {
		t.Fatal(err)
	}
	if len(u.Chats) != 10 {
		t.Fatalf("%d chats listed, want 10", len(u.Chats))
	}
	if u.Chats[0].Bytes != 1200 || u.Chats[9].Bytes != 300 {
		t.Fatalf("not the biggest first: %d ... %d", u.Chats[0].Bytes, u.Chats[9].Bytes)
	}
}

// Clearing the cache removes received files, and nothing else: an offer nobody accepted, a pinned file
// and the record of what was received stay.
func TestClearMediaCacheKeepsOffersPinnedAndHistory(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	one := receive(t, a, b, "one.bin", 1000)
	two := receive(t, a, b, "two.bin", 2000)
	if err := b.app.PinFile(two.ID, true); err != nil {
		t.Fatal(err)
	}
	p3, _ := a.file("three.bin", 500) // offered, not accepted
	t3, err := a.app.SendFile(context.Background(), b.hex(), p3)
	if err != nil {
		t.Fatal(err)
	}
	if err := offerTo(t, a, b); err != nil {
		t.Fatal(err)
	}

	got, err := b.app.ClearMediaCache()
	if err != nil {
		t.Fatal(err)
	}
	if got.Files != 1 || got.Bytes != 1000 {
		t.Fatalf("cleared %+v, want 1 file of 1000 bytes", got)
	}
	if exists(one.Path) {
		t.Error("the file is still on disk")
	}
	if !exists(two.Path) {
		t.Error("a pinned file was removed")
	}
	st := b.state(one.ID)
	if st.State != app.FileDone || !st.Cleared || st.Path != "" {
		t.Fatalf("record of a cleared file: %+v", st)
	}
	if st := b.state(t3.ID); st.State != app.FileOffered {
		t.Fatalf("an unaccepted offer changed to %q", st.State)
	}
	if !b.state(two.ID).Pinned {
		t.Error("pinned flag lost")
	}
	// a second pass finds nothing more
	if again, _ := b.app.ClearMediaCache(); again.Files != 0 {
		t.Fatalf("second clear: %+v", again)
	}
	u, _ := b.app.StorageUsage()
	if u.Media != 2000 || u.MediaFiles != 1 {
		t.Fatalf("usage after clear: %+v", u)
	}
}

// Over the limit the file touched longest ago goes first; opening a file renews it.
func TestMediaLimitEvictsTheLeastRecentlyUsed(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	if err := b.app.SetMediaLimit(5000); err != nil {
		t.Fatal(err)
	}
	f1 := receive(t, a, b, "f1.bin", 2000)
	b.clk.Advance(time.Minute)
	f2 := receive(t, a, b, "f2.bin", 2000)
	b.clk.Advance(time.Minute)
	if _, err := b.app.FileTransferPath(f1.ID); err != nil { // f1 is opened: now the newest
		t.Fatal(err)
	}
	b.clk.Advance(time.Minute)
	f3 := receive(t, a, b, "f3.bin", 2000) // 6000 > 5000
	until(t, "f2 to be evicted", func() bool { return !exists(f2.Path) })
	if !exists(f1.Path) || !exists(f3.Path) {
		t.Fatalf("kept: f1=%v f3=%v, want both", exists(f1.Path), exists(f3.Path))
	}
	if st := b.state(f2.ID); !st.Cleared || st.State != app.FileDone {
		t.Fatalf("evicted record: %+v", st)
	}
}

func TestMediaLimitNeverEvictsPinned(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	f1 := receive(t, a, b, "f1.bin", 2000)
	if err := b.app.PinFile(f1.ID, true); err != nil {
		t.Fatal(err)
	}
	b.clk.Advance(time.Minute)
	f2 := receive(t, a, b, "f2.bin", 2000)
	b.clk.Advance(time.Minute)
	if err := b.app.SetMediaLimit(1000); err != nil { // below even one file
		t.Fatal(err)
	}
	until(t, "f2 to be evicted", func() bool { return !exists(f2.Path) })
	if !exists(f1.Path) {
		t.Fatal("a pinned file was evicted")
	}
	if err := b.app.PinFile(f1.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := b.app.SetMediaLimit(1000); err != nil { // the pin is off: it can go now
		t.Fatal(err)
	}
	until(t, "f1 to be evicted", func() bool { return !exists(f1.Path) })
}

// The limit and the pin survive a restart; the limit refuses nonsense.
func TestMediaLimitAndPinSurviveARestart(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	f1 := receive(t, a, b, "f1.bin", 1000)
	if err := b.app.SetMediaLimit(123456); err != nil {
		t.Fatal(err)
	}
	if err := b.app.PinFile(f1.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := b.app.SetMediaLimit(-1); err == nil {
		t.Error("a negative limit was accepted")
	}
	b.restart()
	if got := b.app.MediaLimit(); got != 123456 {
		t.Fatalf("limit after a restart %d", got)
	}
	if !b.state(f1.ID).Pinned {
		t.Fatal("pin lost in a restart")
	}
	if err := b.app.PinFile("nope", true); err == nil {
		t.Error("a pin on a missing transfer was accepted")
	}
}

// Pictures and video under the set size download without asking; everything else waits for the user.
func TestAutoDownloadPicturesAndVideoUnderTheLimit(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	offer := func(name string, size int) app.Transfer {
		t.Helper()
		p, _ := a.file(name, size)
		tr, err := a.app.SendFile(context.Background(), b.hex(), p)
		if err != nil {
			t.Fatal(err)
		}
		if err := offerTo(t, a, b); err != nil {
			t.Fatal(err)
		}
		return tr
	}
	if got := b.app.AutoDownload(); got != 0 {
		t.Fatalf("auto download is %d by default, want off", got)
	}
	off := offer("off.png", 100)
	if st := b.state(off.ID); st.State != app.FileOffered {
		t.Fatalf("auto download off: state %q", st.State)
	}
	if err := b.app.SetAutoDownload(1000); err != nil {
		t.Fatal(err)
	}
	pic := offer("pic.png", 500)
	vid := offer("clip.mp4", 900)
	big := offer("big.jpg", 1500)
	doc := offer("doc.pdf", 200)
	b.waitState(pic.ID, app.FileDone)
	b.waitState(vid.ID, app.FileDone)
	for _, tr := range []app.Transfer{big, doc} {
		if st := b.state(tr.ID); st.State != app.FileOffered {
			t.Errorf("%s: state %q, want offered", tr.Name, st.State)
		}
	}
	if err := b.app.SetAutoDownload(-5); err == nil {
		t.Error("a negative size was accepted")
	}
}

// A file bigger than the whole ceiling is not thrown away the moment it arrives.
func TestMediaLimitKeepsTheFileThatJustArrived(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	if err := b.app.SetMediaLimit(500); err != nil {
		t.Fatal(err)
	}
	f := receive(t, a, b, "big.bin", 2000)
	time.Sleep(50 * time.Millisecond)
	if !exists(f.Path) || b.state(f.ID).Cleared {
		t.Fatal("the file that just arrived was evicted")
	}
}

// The history lives inside the database: its bytes are shown as history and taken off the database.
func TestStorageUsageSizesTheHistoryInsideTheDatabase(t *testing.T) {
	_, b := pair(t, app.FileLimits{})
	db := t.TempDir()
	writeSized(t, filepath.Join(db, "000.vlog"), 10000)
	hist := newKV()
	_ = hist.Put([]byte("k1"), make([]byte, 3000))
	_ = hist.Put([]byte("k2"), make([]byte, 1996))
	b.storage = []app.StorageDir{{Kind: app.StorageDB, Path: db}}
	b.historyKV = hist
	b.restart()
	u, err := b.app.StorageUsage()
	if err != nil {
		t.Fatal(err)
	}
	if u.History != 5000 || u.DB != 5000 || u.Total != 10000 {
		t.Fatalf("history %d, db %d, total %d; want 5000, 5000, 10000", u.History, u.DB, u.Total)
	}
}

// The cache removes only files directly in the download folder: never one outside it, in a sub-folder, or named by a path that climbs out.
func TestCacheRemovesOnlyFilesInTheDownloadFolder(t *testing.T) {
	_, b := pair(t, app.FileLimits{})
	in := filepath.Join(b.dir, "a.bin")
	for p, want := range map[string]bool{
		in:                                   true,
		filepath.Join(b.dir, "sub", "a.bin"): false,
		filepath.Join(b.dir, "..", "a.bin"):  false,
		filepath.Join(filepath.Dir(b.dir), "a.bin"):               false,
		filepath.Join(b.dir, "..", filepath.Base(b.dir), "a.bin"): true, // the same folder by another way
		"":      false,
		b.dir:   false, // the folder itself
		"a.bin": false,
	} {
		if got := app.InDownloadsForTest(b.app, p); got != want {
			t.Errorf("%q: %v, want %v", p, got, want)
		}
	}
}
