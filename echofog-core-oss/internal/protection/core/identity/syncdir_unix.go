//go:build !windows

package identity

import (
	"errors"
	"os"
	"syscall"
)

// syncDir flushes the names of dir to the disk. A file system that cannot flush a folder says so,
// and there is nothing more to do there.
func syncDir(dir string) (err error) {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	if err := f.Sync(); err != nil && !errors.Is(err, syscall.EINVAL) && !errors.Is(err, syscall.ENOTSUP) {
		return err
	}
	return nil
}
