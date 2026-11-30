package app_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/app"
	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/files"
	"github.com/echofog/echofog-core/internal/v2/mux"
)

// ---- FILES-RESUME-1: a transfer the restart interrupted goes on by itself -----------------------------------------

// closeSources gives back what a process holds open: it goes with the process.
func closeSources(h *holder) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, s := range h.added {
		if c, ok := s.Source.(io.Closer); ok {
			_ = c.Close()
		}
	}
}

// reboot is a restart of the process: the new one has the store and the disk, and shares nothing yet.
// between runs while no process is there.
func (n *fileNode) reboot(between func()) {
	n.t.Helper()
	if err := n.app.Stop(context.Background()); err != nil {
		n.t.Fatal(err)
	}
	closeSources(n.hold)
	n.hold = &holder{}
	if between != nil {
		between()
	}
	n.build()
	if err := n.app.Start(context.Background()); err != nil {
		n.t.Fatal(err)
	}
}

// sending is an outgoing file whose offer b holds, with a running.
func sending(t *testing.T, size int) (a, b *fileNode, path string, data []byte, tr app.Transfer) {
	t.Helper()
	a, b = pair(t, app.FileLimits{})
	if err := a.app.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	path, data = a.file("итоги.json", size)
	tr, err := a.app.SendFile(context.Background(), b.hex(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := offerTo(t, a, b); err != nil {
		t.Fatal(err)
	}
	return a, b, path, data, tr
}

func shared(t *testing.T, n *fileNode, o files.Offer) files.Share {
	t.Helper()
	var sh files.Share
	until(t, "the file to be shared again", func() bool {
		var ok bool
		sh, ok = n.hold.share(o.FID)
		return ok
	})
	return sh
}

func TestOutgoingFileResumesAfterARestart(t *testing.T) {
	a, b, _, data, tr := sending(t, 6*chunk)
	before := a.hold.added[0].Offer
	b.net.failAfter = 3
	b.retry = make(chan struct{}) // the receiver waits while the sender restarts
	if _, err := b.app.AcceptFile(tr.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, tr.ID, func(x app.Transfer) bool { return x.Stalled })

	a.reboot(nil)
	if got := a.state(tr.ID); got.State != app.FileOffered || got.Error != "" {
		t.Fatalf("after the restart %+v", got)
	}
	sh := shared(t, a, before)
	if sh.Offer != before || len(sh.Recipients) != 1 || sh.Recipients[0] != b.node || sh.Authorize != nil {
		t.Fatalf("shared again as %+v to %x", sh.Offer, sh.Recipients)
	}
	if n := len(a.log.of(chatpb.PersonalMessageType_MSG_TYPE_FILE, b.node)); n > 1 {
		t.Fatalf("the offer was sent %d times", n)
	}
	close(b.retry)
	done := b.waitState(tr.ID, app.FileDone)
	if disk, _ := os.ReadFile(done.Path); !bytes.Equal(disk, data) {
		t.Fatal("the file differs")
	}
	if _, _, puts := b.net.stats(); puts != 6 {
		t.Fatalf("%d chunks fetched in all, want 6", puts)
	}
	if got := a.waitState(tr.ID, app.FileDone); got.Error != "" || got.Done != int64(len(data)) {
		t.Fatalf("the sender %+v", got)
	}
}

func TestOutgoingFileWhoseSourceIsGoneOrChangedFailsAfterARestart(t *testing.T) {
	cases := []struct {
		name   string
		change func(t *testing.T, path string, data []byte)
		want   string
	}{
		{"removed", func(t *testing.T, p string, _ []byte) {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
		}, app.FileErrSourceMissing},
		{"a directory now", func(t *testing.T, p string, _ []byte) {
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(p, 0o700); err != nil {
				t.Fatal(err)
			}
		}, app.FileErrSourceMissing},
		{"another size", func(t *testing.T, p string, d []byte) {
			if err := os.WriteFile(p, append(d, 'x'), 0o600); err != nil {
				t.Fatal(err)
			}
		}, app.FileErrSourceChanged},
		{"the same size, other bytes", func(t *testing.T, p string, d []byte) {
			d = bytes.Clone(d)
			d[len(d)-1] ^= 1
			if err := os.WriteFile(p, d, 0o600); err != nil {
				t.Fatal(err)
			}
		}, app.FileErrSourceChanged},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a, _, path, data, tr := sending(t, chunk+100)
			a.reboot(func() { c.change(t, path, data) })
			got := a.waitState(tr.ID, app.FileFailed)
			if got.Error != c.want {
				t.Fatalf("error %q, want %q", got.Error, c.want)
			}
			if len(a.hold.added) != 0 {
				t.Fatal("a file that is not the offered one was shared")
			}
		})
	}
}

// the record is final once it failed: the next start does not bring it back
func TestAFailedResumeStaysFailed(t *testing.T) {
	a, _, path, data, tr := sending(t, 100)
	a.reboot(func() { _ = os.Remove(path) })
	a.waitState(tr.ID, app.FileFailed)
	a.reboot(func() { _ = os.WriteFile(path, data, 0o600) })
	if got := a.state(tr.ID); got.State != app.FileFailed || got.Error != app.FileErrSourceMissing {
		t.Fatalf("%+v", got)
	}
}

func TestACancelledOfferIsNotSharedAfterARestart(t *testing.T) {
	a, b, _, _, tr := sending(t, 100)
	a.clk.Advance(time.Second)
	later := offered(t, a, b, "later.bin")
	if err := a.app.CancelFile(tr.ID); err != nil {
		t.Fatal(err)
	}
	a.reboot(nil)
	until(t, "the other offer to be shared again", func() bool {
		a.hold.mu.Lock()
		defer a.hold.mu.Unlock()
		return len(a.hold.added) > 0
	})
	a.hold.mu.Lock()
	shares, id := len(a.hold.added), idOf(a.hold.added[0].Offer)
	a.hold.mu.Unlock()
	if got := a.state(tr.ID); got.State != app.FileCancelled || shares != 1 || id != later {
		t.Fatalf("%+v, %d shares, the first %s", got, shares, id)
	}
}

// the symptom: a file posted in a channel, then a restart of the author's client
func TestGroupFileIsServedAgainAfterTheAuthorRestarts(t *testing.T) {
	var cfgs []app.Config
	groupWorldConfig = func(c *app.Config) { cfgs = append(cfgs, *c) }
	t.Cleanup(func() { groupWorldConfig = nil })
	w, ns, g1 := team(t, 2)
	alice, bob := ns[0], ns[1]
	ctx := context.Background()
	if err := alice.app.Start(ctx); err != nil {
		t.Fatal(err)
	}
	path, data := writeTemp(t, 2000)
	tr, err := alice.app.SendGroupFile(ctx, g1, "", "", path)
	if err != nil {
		t.Fatal(err)
	}
	w.drain()
	fid := alice.hold.added[0].Offer.FID

	if err := alice.app.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	closeSources(alice.hold)
	alice.hold = &holder{}
	cfg := cfgs[0]
	cfg.Files = alice.hold
	again, err := app.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	alice.app = again
	w.fw.mu.Lock()
	w.fw.nodes[alice.node] = &fileNode{node: alice.node, hold: alice.hold, app: again}
	w.fw.mu.Unlock()
	if err := again.Start(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.CancelFile(tr.ID); _ = again.Stop(ctx) })

	var sh files.Share
	until(t, "the group file to be shared again", func() bool {
		var ok bool
		sh, ok = alice.hold.share(fid)
		return ok
	})
	if sh.Authorize == nil || !sh.Authorize(bob.node) || sh.Authorize([32]byte{9}) {
		t.Fatal("the share is not ruled by the log of the group")
	}
	got := accepted(t, bob, tr.ID)
	if b, err := os.ReadFile(got.Path); err != nil || !bytes.Equal(b, data) {
		t.Fatalf("the bytes differ: %v", err)
	}
	if st, _ := again.GetFileTransfer(tr.ID); st.State != app.FileOffered || st.Error != "" {
		t.Fatalf("the author %+v", st)
	}
}

// more downloads than may run at once: each goes on when a slot is free
func TestDownloadsOverTheLimitGoOnOneByOneAfterARestart(t *testing.T) {
	a, b := pair(t, app.FileLimits{})
	if err := b.app.Start(context.Background()); err != nil { // an app that never ran has nothing to stop
		t.Fatal(err)
	}
	b.net.block = make(chan struct{})
	var ids []string
	for _, name := range []string{"1.bin", "2.bin", "3.bin"} {
		path, _ := a.file(name, 2*chunk)
		tr, err := a.app.SendFile(context.Background(), b.hex(), path)
		if err != nil {
			t.Fatal(err)
		}
		if err := offerTo(t, a, b); err != nil {
			t.Fatal(err)
		}
		if _, err := b.app.AcceptFile(tr.ID); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, tr.ID)
	}
	until(t, "three fetches", func() bool { _, in, _ := b.net.stats(); return in == 3 })
	b.lim.MaxActive = 1
	b.reboot(nil)
	until(t, "one fetch", func() bool { _, in, _ := b.net.stats(); return in == 1 })
	if calls, in, _ := b.net.stats(); calls != 4 || in != 1 {
		t.Fatalf("%d calls, %d running with one slot", calls, in)
	}
	close(b.net.block)
	for _, id := range ids {
		b.waitState(id, app.FileDone)
	}
}

// a node that cannot be reached yet (right after a start) is waited for, not a failed transfer
func TestAnUnreachableSenderIsWaitedFor(t *testing.T) {
	net := app.FetchOver(func(context.Context, [32]byte) (*mux.Stream, error) {
		return nil, errors.New("node: no device of the account offers files")
	})
	err := net.Fetch(context.Background(), [32]byte{1}, files.Offer{}, nil, files.FetchOptions{})
	if !files.Waiting(err) {
		t.Fatalf("%v ends the transfer", err)
	}
}

// receiving is a running b that accepted the files a sent it, each of two chunks, their fetches held back.
func receiving(t *testing.T, lim app.FileLimits, n int) (a, b *fileNode, ids []string) {
	t.Helper()
	a, b = pair(t, lim)
	if err := b.app.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	b.net.block = make(chan struct{})
	for i := range n {
		ids = append(ids, offered(t, a, b, fmt.Sprintf("%d.bin", i)))
		if _, err := b.app.AcceptFile(ids[i]); err != nil {
			t.Fatal(err)
		}
	}
	until(t, "the fetches", func() bool { _, in, _ := b.net.stats(); return in == n })
	return a, b, ids
}

// offered sends a file of two chunks from a to b, who does not answer yet.
func offered(t *testing.T, a, b *fileNode, name string) string {
	t.Helper()
	path, _ := a.file(name, 2*chunk)
	tr, err := a.app.SendFile(context.Background(), b.hex(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := offerTo(t, a, b); err != nil {
		t.Fatal(err)
	}
	return tr.ID
}

// ---- review: slots ------------------------------------------------------------------------------------------------

// a download that waits for its sender holds no slot, and needs one again before it goes on
func TestADownloadWaitingForItsSenderHoldsNoSlot(t *testing.T) {
	a, b := pair(t, app.FileLimits{MaxActive: 1})
	first, second := offered(t, a, b, "1.bin"), offered(t, a, b, "2.bin")
	b.net.failAfter = 1
	b.retry = make(chan struct{})
	if _, err := b.app.AcceptFile(first); err != nil {
		t.Fatal(err)
	}
	waitFor(t, b, first, func(x app.Transfer) bool { return x.Stalled })
	b.net.mu.Lock()
	b.net.block = make(chan struct{})
	b.net.mu.Unlock()
	if _, err := b.app.AcceptFile(second); err != nil {
		t.Fatalf("a waiting download kept the only slot: %v", err)
	}
	until(t, "the second fetch", func() bool { _, in, _ := b.net.stats(); return in == 1 })
	b.retry <- struct{}{} // its time to try again, but the slot is taken: it waits on
	b.retry <- struct{}{}
	if calls, _, _ := b.net.stats(); calls != 2 || !b.state(first).Stalled {
		t.Fatalf("%d fetches with one slot, the first %+v", calls, b.state(first))
	}
	close(b.net.block)
	b.waitState(second, app.FileDone)
	close(b.retry)
	b.waitState(first, app.FileDone)
}

// after a restart a sender that is not there does not hold back the downloads queued behind its own
func TestAnAbsentSenderDoesNotHoldTheQueueAfterARestart(t *testing.T) {
	_, b, ids := receiving(t, app.FileLimits{}, 2)
	b.lim.MaxActive = 1
	b.reboot(func() {
		b.net.block = nil
		b.net.failAfter = 1 // whichever goes first loses its sender after one chunk
		b.retry = make(chan struct{})
	})
	until(t, "one download to arrive while the other waits", func() bool {
		x, y := b.state(ids[0]), b.state(ids[1])
		return x.State == app.FileDone && y.Stalled || y.State == app.FileDone && x.Stalled
	})
}

// ---- review: blocked contacts -------------------------------------------------------------------------------------

func TestAfterARestartNothingIsOfferedToABlockedContact(t *testing.T) {
	a, b, _, _, tr := sending(t, 100)
	if err := a.app.Block(b.hex()); err != nil {
		t.Fatal(err)
	}
	a.reboot(nil)
	got := a.waitState(tr.ID, app.FileFailed)
	if got.Error != app.FileErrShare || len(a.hold.added) != 0 {
		t.Fatalf("%+v, %d shares", got, len(a.hold.added))
	}
}

func TestAfterARestartNothingIsFetchedFromABlockedContact(t *testing.T) {
	a, b, ids := receiving(t, app.FileLimits{}, 1)
	c := a.w.node(t, 13, app.FileLimits{})
	c.befriend(b)
	b.befriend(c)
	b.clk.Advance(time.Second) // taken up after the one from a: the oldest go first
	other := offered(t, c, b, "other.bin")
	if _, err := b.app.AcceptFile(other); err != nil {
		t.Fatal(err)
	}
	until(t, "both fetches", func() bool { _, in, _ := b.net.stats(); return in == 2 })
	if err := b.app.Block(a.hex()); err != nil {
		t.Fatal(err)
	}
	b.reboot(nil)
	until(t, "the other download to go on", func() bool { calls, _, _ := b.net.stats(); return calls >= 3 })
	if calls, in, _ := b.net.stats(); calls != 3 || in != 1 {
		t.Fatalf("%d fetches, %d running: the node called a blocked contact", calls, in)
	}
	if got := b.state(ids[0]); got.State != app.FileActive || !got.Stalled {
		t.Fatalf("%+v", got)
	}
}

// ---- review: stop -------------------------------------------------------------------------------------------------

// an offer accepted by itself (a picture, a voice clip) may come while Stop waits: neither it nor the
// downloads queued after a restart outlive the Stop
func TestStopEndsWhatIsAcceptedWhileItWaits(t *testing.T) {
	a, b, _ := receiving(t, app.FileLimits{}, 3)
	late := offered(t, a, b, "late.bin")
	b.lim.MaxActive = 2
	b.reboot(nil)
	until(t, "two fetches", func() bool { _, in, _ := b.net.stats(); return in == 2 })
	var once atomic.Bool
	b.net.mu.Lock()
	b.net.cancelled = func() {
		if once.CompareAndSwap(false, true) {
			until(t, "a free slot", func() bool {
				_, err := b.app.AcceptFile(late)
				return !errors.Is(err, app.ErrTooManyTransfers)
			})
		}
	}
	b.net.mu.Unlock()
	stopped := make(chan error, 1)
	go func() { stopped <- b.app.Stop(context.Background()) }()
	select {
	case err := <-stopped:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Error("Stop does not return: a fetch started while it waited")
		list, _ := b.app.ListFileTransfers("")
		for _, tr := range list {
			_ = b.app.CancelFile(tr.ID)
		}
		<-stopped
		return
	}
	if _, in, _ := b.net.stats(); in != 0 {
		t.Fatalf("%d fetches outlived Stop", in)
	}
}
