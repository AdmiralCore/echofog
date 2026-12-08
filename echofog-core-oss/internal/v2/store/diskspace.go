package store

import (
	"errors"
	"sync"
	"time"
)

// ErrDiskFull refuses a write because the disk has too little room left. badger writes through mapped files: a
// disk that fills up under it can kill the process, so the store stops well before that. Nothing of a refused
// write is stored.
var ErrDiskFull = errors.New("store: not enough disk space")

// spaceReserve is the room kept free beyond two memtables, for compaction and the files badger makes ahead.
const spaceReserve = 32 << 20

type spaceGuard struct {
	free    func(dir string) (uint64, error)
	every   time.Duration
	reserve uint64

	mu     sync.Mutex
	off    bool // not armed yet
	asking bool // a writer is asking about the room now
	at     time.Time
	full   bool
}

// Arm ends the grace of Options.ArmLater.
func (s *Store) Arm() {
	s.space.mu.Lock()
	defer s.space.mu.Unlock()
	s.space.off = false
}

// room says whether a write may go ahead. An answer that cannot be had does not stop it.
//
// The question can take seconds on a busy disk. It is asked outside the lock and by one writer at a time; the others go
// by the last answer, so that a stop does not stand behind somebody else's question.
func (g *spaceGuard) room(dir string) error {
	if g.free == nil {
		return nil
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.off {
		return nil
	}
	if !g.asking && (g.at.IsZero() || time.Since(g.at) >= g.every) {
		g.asking = true
		g.mu.Unlock()
		n, err := g.free(dir)
		g.mu.Lock()
		g.full, g.at, g.asking = err == nil && n < g.reserve, time.Now(), false
	}
	if g.full {
		return ErrDiskFull
	}
	return nil
}
