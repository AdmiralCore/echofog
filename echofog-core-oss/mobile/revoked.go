package mobile

import (
	"errors"
	"log/slog"
	"os"
	"path/filepath"
)

// errNotRevoked refuses to erase a profile that was not removed from its account, or is not a linked copy.
var errNotRevoked = errors.New("mobile: this device is not a removed copy of an account")

// wipeRevoked erases the profile of a removed device (DEVICE-REVOKE-1). The node is stopped first, which waits for the
// calls in flight (this one too), so the work goes on after the call has answered.
func (i *instance) wipeRevoked() error {
	if !i.app.DeviceState().Erase || i.dataDir == "" {
		return errNotRevoked
	}
	dir := i.dataDir
	go func() {
		if err := Stop(); err != nil {
			slog.Warn("mobile: stopping a removed device", "err", err)
		}
		if err := eraseDir(dir); err != nil {
			slog.Warn("mobile: erasing a removed device", "err", err)
		}
	}()
	return nil
}

// eraseDir removes what dir holds, the account file first: whatever else fails, the profile does not open again.
func eraseDir(dir string) error {
	var errs []error
	for _, name := range []string{linkedFile, linkSeedFile, identityFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, err)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	for _, e := range entries {
		errs = append(errs, os.RemoveAll(filepath.Join(dir, e.Name())))
	}
	return errors.Join(errs...)
}
