package app

import (
	"context"
	"errors"
	"io"
	"os"
	"sort"
	"time"

	"github.com/echofog/echofog-core/internal/v2/files"
)

// A restart does not end a transfer. The sender serves its file again under the offer its recipients
// hold (the same file id, so a download goes on from the chunks it has), and the receiver goes on with
// the downloads it had accepted. Nothing new goes over the wire.

// resumeFiles goes on with the transfers the last process left unfinished. A file is hashed again before
// it is shared, which takes a while for a large one, so Start does not wait.
func (a *App) resumeFiles() {
	s := &a.fx
	s.mu.Lock()
	defer s.mu.Unlock()
	a.load()
	out := a.interruptedLocked(DirOut)
	root := a.ctx()
	s.wg.Add(2)
	go a.sweepWhile(root, a.limits().SweepEvery)
	go func() {
		defer s.wg.Done()
		a.resumeDownloads(root)
		a.sweep() // an offer nobody took in time is not shared again
		for _, x := range out {
			a.shareAgain(root, x)
		}
	}()
}

// sweepWhile ends the offers whose time is over while the app runs, so that their sources do not wait for
// somebody to look at the transfers.
func (a *App) sweepWhile(root context.Context, every time.Duration) {
	defer a.fx.wg.Done()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-root.Done():
			return
		case <-t.C:
			a.sweep()
		}
	}
}

// interruptedLocked lists the transfers of one direction that wait to go on, oldest first.
func (a *App) interruptedLocked(dir string) (out []*xfer) {
	for _, x := range a.fx.m {
		if x.resume && !x.running && x.rec.Dir == dir && !final(x.rec.State) {
			out = append(out, x)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].rec.Created != out[j].rec.Created {
			return out[i].rec.Created < out[j].rec.Created
		}
		return out[i].rec.ID < out[j].rec.ID
	})
	return out
}

// resumeQueued is resumeDownloads for a run that gives its slot up.
func (a *App) resumeQueued() {
	a.fx.mu.Lock()
	root := a.fx.root
	a.fx.mu.Unlock()
	if root != nil {
		a.resumeDownloads(root)
	}
}

// resumeDownloads starts the interrupted downloads as far as there are slots; run calls it again when
// one frees. The fetches live under root, so a Stop that comes meanwhile ends them too.
func (a *App) resumeDownloads(root context.Context) {
	if a.cfg.FileNet == nil {
		return
	}
	a.fx.mu.Lock()
	pending := a.interruptedLocked(DirIn)
	a.fx.mu.Unlock()
	for _, x := range pending {
		if root.Err() != nil {
			return
		}
		if !a.mayResume(x.offer.Sender, x.rec.Group) {
			a.fx.mu.Lock()
			x.resume = false
			a.fx.mu.Unlock()
			continue
		}
		_, err := a.accept(root, x.rec.ID)
		if errors.Is(err, ErrTooManyTransfers) {
			return
		}
		if err != nil && root.Err() == nil { // after a Stop the next Start tries again
			a.fx.mu.Lock()
			x.resume = false // it stays as it is: the user may accept it again or cancel it
			a.fx.mu.Unlock()
		}
	}
}

// mayResume says whether the rule a transfer was taken under still holds for the other side: a contact
// that is not blocked; in a group a member need not be a contact (addIncomingIn).
func (a *App) mayResume(peer [32]byte, group string) bool {
	err := a.contactOK(peer)
	return err == nil || group != "" && !errors.Is(err, ErrBlocked)
}

// shareAgain serves an outgoing file again. The offer is not sent again: the chat keeps its own messages
// until they arrive.
func (a *App) shareAgain(ctx context.Context, x *xfer) {
	if a.cfg.Files == nil || ctx.Err() != nil {
		return
	}
	s := &a.fx
	s.mu.Lock()
	wanted := x.resume && x.rec.State == FileOffered
	path, group := x.rec.Path, x.rec.Group
	s.mu.Unlock()
	if !wanted {
		return
	}
	var to [][32]byte // of a file to a contact; a group's file is ruled by its log at every request
	if group == "" {
		for n := range x.members { // not written after the record is made
			if a.mayResume(n, "") {
				to = append(to, n)
			}
		}
		if len(to) == 0 {
			a.fail(x, errors.New(FileErrShare))
			return
		}
	}
	sh, f, why := reopen(ctx, path, x.offer)
	if ctx.Err() != nil { // stopped: the next start tries again
		if f != nil {
			_ = f.Close()
		}
		return
	}
	if why != "" {
		a.fail(x, errors.New(why))
		return
	}
	sh.Recipients = to
	if group != "" {
		sh.Authorize = a.fileAuth(x.offer.FID)
	}
	s.mu.Lock()
	if final(x.rec.State) { // cancelled or expired while it was hashed
		s.mu.Unlock()
		_ = f.Close()
		return
	}
	x.src, x.resume = f, false
	s.mu.Unlock()
	if err := a.cfg.Files.Add(sh); err != nil {
		a.fail(x, errors.New(FileErrShare))
	}
	s.mu.Lock()
	ended := final(x.rec.State)
	s.mu.Unlock()
	if ended { // it ended while it was being added: the share must not outlive it
		a.release(x)
	}
}

// reopen opens the source of an offer and checks that it still is the file that was offered. why is the
// code of the failure, empty on success.
func reopen(ctx context.Context, path string, o files.Offer) (sh files.Share, f *os.File, why string) {
	st, err := os.Stat(path)
	if err != nil || !st.Mode().IsRegular() {
		return sh, nil, FileErrSourceMissing
	}
	if st.Size() != int64(o.Size) {
		return sh, nil, FileErrSourceChanged
	}
	if f, err = os.Open(path); err != nil {
		return sh, nil, FileErrSourceMissing
	}
	sh, err = files.PrepareShare(stoppable{ctx, f}, st.Size(), o.Name, o.Mime, o.Sender, nil)
	switch {
	case err != nil:
		why = FileErrSourceMissing
	case sh.Offer.Root != o.Root:
		why = FileErrSourceChanged
	}
	if why != "" {
		_ = f.Close()
		return files.Share{}, nil, why
	}
	sh.Offer, sh.Source = o, f // the offer the recipients hold, not the new file id
	return sh, f, ""
}

// stoppable lets Stop end the hashing of a large file.
type stoppable struct {
	ctx context.Context
	r   io.ReaderAt
}

func (s stoppable) ReadAt(p []byte, off int64) (int, error) {
	if err := s.ctx.Err(); err != nil {
		return 0, err
	}
	return s.r.ReadAt(p, off)
}
