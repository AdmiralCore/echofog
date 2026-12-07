package app

import (
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"sync"

	"github.com/echofog/echofog-core/internal/services/filexfer"
	"github.com/echofog/echofog-core/internal/v2/files"
)

// An offer may wait for weeks, and nobody is told when it is declined. It therefore holds no open file: only the
// path, the size and the hash tree. The file is opened for the transfers that run, and what is read from it is
// checked against the tree, so a file that changed since it was offered is not sent as if it were that one.

var errSourceOver = errors.New("app: the source of this offer is not served")

// fileSource is the files.Transient of an offered file.
type fileSource struct {
	path string
	size int64
	tree *filexfer.Tree
	// gone ends the offer: why is the code of the failure. Called without mu.
	gone func(why string)

	mu    sync.Mutex
	f     *os.File
	users int // transfers that hold f
	over  bool
}

var _ files.Transient = (*fileSource)(nil)

// openLocked opens the file; why is set when it is not the file that was offered any more. Another failure
// (a file held by some other program) says nothing about the offer.
func (s *fileSource) openLocked() (f *os.File, why string, err error) {
	if s.over {
		return nil, "", errSourceOver
	}
	st, err := os.Stat(s.path)
	switch {
	case errors.Is(err, fs.ErrNotExist) || err == nil && !st.Mode().IsRegular():
		return nil, FileErrSourceMissing, errSourceOver
	case err != nil:
		return nil, "", err
	case st.Size() != s.size:
		return nil, FileErrSourceChanged, errSourceOver
	}
	f, err = os.Open(s.path)
	return f, "", err
}

func (s *fileSource) ended(why string) {
	if why != "" && s.gone != nil {
		s.gone(why)
	}
}

// Acquire opens the file for one transfer.
func (s *fileSource) Acquire() error {
	s.mu.Lock()
	var why string
	var err error
	if s.f == nil {
		s.f, why, err = s.openLocked()
	}
	if err == nil {
		s.users++
	}
	s.mu.Unlock()
	s.ended(why)
	return err
}

// Release ends one transfer's hold; the last one closes the file.
func (s *fileSource) Release() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.users > 0 {
		s.users--
	}
	if s.users == 0 {
		s.closeLocked()
	}
}

func (s *fileSource) closeLocked() {
	if s.f != nil {
		_ = s.f.Close()
		s.f = nil
	}
}

// Close ends the offer: nothing is read from it again.
func (s *fileSource) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.over = true
	s.closeLocked()
	return nil
}

// Open reports whether the file is open now.
func (s *fileSource) Open() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.f != nil
}

// ReadAt reads from the file a transfer holds, or opens it for this one read. A whole chunk is checked
// against the tree.
func (s *fileSource) ReadAt(p []byte, off int64) (int, error) {
	s.mu.Lock()
	f, mine := s.f, false
	var why string
	var err error
	if f == nil {
		f, why, err = s.openLocked()
		mine = err == nil
	}
	if err != nil {
		s.mu.Unlock()
		s.ended(why)
		return 0, err
	}
	n, err := f.ReadAt(p, off)
	if mine {
		_ = f.Close()
	}
	s.mu.Unlock()
	if off%files.ChunkSize == 0 && int64(len(p)) == min(int64(files.ChunkSize), s.size-off) {
		i := int(off / files.ChunkSize)
		if n != len(p) || i >= s.tree.Leaves() || filexfer.LeafHash(p) != s.tree.Leaf(i) {
			s.ended(FileErrSourceChanged)
			return 0, errSourceOver
		}
		if err == io.EOF {
			err = nil
		}
	}
	return n, err
}

// sourceOf is the source of the share of the file at path.
func (a *App) sourceOf(path string, sh files.Share) *fileSource {
	fid := sh.Offer.FID
	return &fileSource{path: path, size: int64(sh.Offer.Size), tree: sh.Tree,
		gone: func(why string) { a.sourceGone(fid, why) }}
}

// sourceGone ends a waiting offer whose file is not there to be sent.
func (a *App) sourceGone(fid [16]byte, why string) {
	a.fx.mu.Lock()
	x, err := a.get(hex.EncodeToString(fid[:]))
	if err != nil || x.rec.Dir != DirOut || final(x.rec.State) {
		a.fx.mu.Unlock()
		return
	}
	x.rec.State, x.rec.Error = FileFailed, why
	a.save(x)
	t := snap(x)
	a.fx.mu.Unlock()
	a.release(x)
	a.emit(t)
}
