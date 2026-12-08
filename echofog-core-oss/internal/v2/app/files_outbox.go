package app

import (
	"os"
	"path/filepath"
	"time"
)

// A host that cannot hand over the user's own file (a phone) copies it to root/<folder>/<name> and offers the copy.

// SweepSources removes the folders of root that no transfer needs any more: one whose offers have all ended goes
// at once and its transfers are marked cleared; one no transfer knows of (a copy being made, or left by a send that
// failed) goes when nothing in it was written for grace. It answers how many folders went.
func (a *App) SweepSources(root string, grace time.Duration) (removed int) {
	a.sweep() // an offer nobody took in time ends here
	entries, err := os.ReadDir(root)
	if err != nil {
		return 0
	}
	for _, e := range entries {
		dir := filepath.Join(root, e.Name())
		touched := lastWritten(dir)
		var changed []Transfer
		var refs []*xfer
		live := false
		// the lock is held over the removal: no offer is made of a copy that is going away
		a.fx.mu.Lock()
		a.load()
		for _, x := range a.fx.m {
			if x.rec.Dir == DirOut && x.rec.Path != "" && filepath.Dir(filepath.Clean(x.rec.Path)) == dir {
				refs = append(refs, x)
				live = live || !final(x.rec.State)
			}
		}
		if !live && (len(refs) > 0 || a.now().Sub(touched) >= grace) && os.RemoveAll(dir) == nil {
			removed++
			for _, x := range refs {
				if !x.rec.Cleared {
					x.rec.Cleared = true
					a.save(x)
					changed = append(changed, snap(x))
				}
			}
		}
		a.fx.mu.Unlock()
		a.emit(changed...)
	}
	return removed
}

// lastWritten is when path, or a file right in it, was written last. A link is not followed.
func lastWritten(path string) (t time.Time) {
	st, err := os.Lstat(path)
	if err != nil {
		return t
	}
	t = st.ModTime()
	if !st.IsDir() {
		return t
	}
	entries, _ := os.ReadDir(path)
	for _, e := range entries {
		if in, err := e.Info(); err == nil && in.ModTime().After(t) {
			t = in.ModTime()
		}
	}
	return t
}
