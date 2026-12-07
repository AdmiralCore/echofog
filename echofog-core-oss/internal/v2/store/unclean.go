package store

import (
	"os"
	"path/filepath"
)

// uncleanMark is in the directory while the store is open. Finding it at Open means the process before was killed
// or lost power: the time a half-written value could have been left.
const uncleanMark = "unclean"

func (s *Store) markUnclean() {
	mark := filepath.Join(s.dir, uncleanMark)
	_, err := os.Stat(mark)
	s.unclean = err == nil
	if err := os.WriteFile(mark, nil, 0o600); err != nil && s.log != nil {
		s.log.Warn("store: could not mark the store as open", "err", err)
	}
}

func (s *Store) markClean() { _ = os.Remove(filepath.Join(s.dir, uncleanMark)) }

// Damage says whether the run before ended without closing the store, and how many values that do not open have
// been met since it was opened. A service that can repair its records looks them over when either says so.
func (n *namespace) Damage() (unclean bool, seen uint64) {
	return n.store.unclean, n.store.damaged.Load()
}
