package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
)

// A download that runs out of room waits with the reason and goes on from what it has.
func TestDiskFullDownloadWaitsAndResumes(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	path, _ := a.file("big.bin", 4*chunk)
	tr, _ := a.app.SendFile(context.Background(), b.hex(), path)
	_ = offerTo(t, a, b)
	b.net.block = make(chan struct{})
	if _, err := b.app.AcceptFile(tr.ID); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	b.free = 1000
	b.mu.Unlock()
	close(b.net.block)
	got := waitFor(t, b, tr.ID, func(x app.Transfer) bool { return x.Stalled || x.State != app.FileActive })
	if got.State != app.FileActive || !got.Stalled || got.Error != app.FileErrDiskFull {
		t.Fatalf("on a full disk: %q stalled=%v %q", got.State, got.Stalled, got.Error)
	}
	b.mu.Lock()
	b.free = 1 << 40
	b.mu.Unlock()
	if got := b.waitState(tr.ID, app.FileDone); got.Error != "" {
		t.Fatalf("done with %q", got.Error)
	}
}

// The window is told when room runs low, when it is gone and when it is back: once for each change.
func TestDiskNoticeAppearsAndLeaves(t *testing.T) {
	_, b := pair(t, app.FileLimits{})
	var got []app.NoticeKind
	defer b.app.Subscribe(func(n app.Notice) { got = append(got, n.Kind) })()
	for _, free := range []uint64{1 << 40, 150 << 20, 150 << 20, 10 << 20, 10 << 20, 1 << 40, 1 << 40} {
		b.mu.Lock()
		b.free = free
		b.mu.Unlock()
		b.app.CheckDisk()
	}
	want := []app.NoticeKind{app.NoticeDiskLow, app.NoticeDiskFull, app.NoticeDiskOK}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("notices %v, want %v", got, want)
	}
}

// The watch runs by itself once the app has started.
func TestDiskWatchRunsOnStart(t *testing.T) {
	_, b := pair(t, app.FileLimits{})
	b.mu.Lock()
	b.free = 10 << 20
	b.mu.Unlock()
	said := make(chan app.NoticeKind, 4)
	defer b.app.Subscribe(func(n app.Notice) { said <- n.Kind })()
	if err := b.app.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	select {
	case k := <-said:
		if k != app.NoticeDiskFull {
			t.Fatalf("said %q", k)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("nothing said")
	}
}

// A window that was opened after the warning still hears of it: it is said again while it holds.
func TestDiskNoticeRepeatsWhileItHolds(t *testing.T) {
	_, b := pair(t, app.FileLimits{})
	var got []app.NoticeKind
	defer b.app.Subscribe(func(n app.Notice) { got = append(got, n.Kind) })()
	look := func(free uint64) {
		b.mu.Lock()
		b.free = free
		b.mu.Unlock()
		b.app.CheckDisk()
	}
	look(10 << 20)
	b.app.DiskRepeatNow()
	look(10 << 20)
	look(1 << 40)
	b.app.DiskRepeatNow()
	look(1 << 40) // that there is room is said once
	want := []app.NoticeKind{app.NoticeDiskFull, app.NoticeDiskFull, app.NoticeDiskOK}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Fatalf("notices %v, want %v", got, want)
	}
}
