//go:build !windows

package node

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// dirHeld tries the lock badger puts on the directory of an open database, and lets it go at once.
func dirHeld(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer f.Close() // which gives the lock up
	return errors.Is(unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB), unix.EWOULDBLOCK)
}
