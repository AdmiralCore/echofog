// This file is not part of upstream memcall: see README.EchoFog.md.

package memcall

import (
	"fmt"
	"log/slog"
	"strings"
	"sync"
)

var (
	refusedMu sync.Mutex
	refused   = map[*byte]struct{}{} // regions that were handed out unlocked
	refusal   error                  // the first refusal of the process
	watchers  []func(error)
)

// start names a region by the address of its first byte.
func start(b []byte) *byte {
	if len(b) == 0 {
		return nil
	}
	return &b[0]
}

// withoutAddress turns a platform's refusal to lock b into an error fit for a journal: the size
// and the reason. The platform files put the address of the region into theirs.
func withoutAddress(b []byte, err error) error {
	if err == nil {
		return nil
	}
	reason := "reason unknown"
	if _, tail, ok := strings.Cut(err.Error(), "[Err: "); ok {
		reason = strings.TrimSuffix(tail, "]")
	}
	return fmt.Errorf("memory lock of %d bytes refused: %s", len(b), reason)
}

// TryLock locks the pages of b and reports a refusal to the caller. It is for finding out whether
// locking works; Lock is what holds secrets.
func TryLock(b []byte) error {
	return withoutAddress(b, lockPages(b))
}

// Lock locks the pages of b where the system allows it. A refusal is not an error: the region
// stays in ordinary memory, the process says so once in the log, and the functions registered with
// OnRefused are told. memguard panics on an error from here and, under its own locks, never
// returns from that panic.
func Lock(b []byte) error {
	err := withoutAddress(b, lockPages(b))

	refusedMu.Lock()
	defer refusedMu.Unlock()
	if err == nil {
		delete(refused, start(b))
		return nil
	}
	refused[start(b)] = struct{}{}
	if refusal == nil {
		refusal = err
		slog.Warn("блокировка памяти недоступна")
		// the caller may hold locks of its own: the watchers run apart from it
		for _, fn := range watchers {
			go fn(err)
		}
		watchers = nil
	}
	return nil
}

// Unlock unlocks the pages of b. For a region that Lock could not lock, a failure to unlock is not
// an error either.
func Unlock(b []byte) error {
	err := unlockPages(b)

	refusedMu.Lock()
	defer refusedMu.Unlock()
	if _, was := refused[start(b)]; was {
		delete(refused, start(b))
		return nil
	}
	return err
}

// Refused returns the first refusal Lock has met, or nil.
func Refused() error {
	refusedMu.Lock()
	defer refusedMu.Unlock()
	return refusal
}

// OnRefused calls fn, in its own goroutine, once Lock has been refused; at once if it already was.
func OnRefused(fn func(error)) {
	refusedMu.Lock()
	defer refusedMu.Unlock()
	if refusal != nil {
		go fn(refusal)
		return
	}
	watchers = append(watchers, fn)
}
