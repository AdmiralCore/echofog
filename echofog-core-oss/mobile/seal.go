package mobile

import (
	"errors"
	"os"
	"path/filepath"
)

// The file steps of sealing the account, replaced by tests.
var (
	syncFile   = (*os.File).Sync
	syncDir    = syncDirectory
	renameFile = os.Rename
)

// writeAccountFile puts blob in place as the account file of dir, so that a power cut leaves either no
// account or the whole one: the bytes are on disk before the file takes its name, and the name (with the
// directory, if it is new) before the call returns without an error. A failure before the rename leaves
// nothing behind; a directory that cannot be synced after it is still an error, and the file stays: an
// account is never removed.
func writeAccountFile(dir string, blob []byte) (err error) {
	return writeSealedFile(dir, identityFile, blob)
}

// writeSealedFile is writeAccountFile for the file called name.
func writeSealedFile(dir, name string, blob []byte) (err error) {
	_, statErr := os.Stat(dir)
	newDir := errors.Is(statErr, os.ErrNotExist)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, name)
	tmp := path + ".tmp"
	defer func() {
		if err != nil {
			_ = os.Remove(tmp) // gone already once the rename took it
		}
	}()
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(blob)
	if err == nil {
		err = syncFile(f)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := renameFile(tmp, path); err != nil {
		return err
	}
	if err := syncDir(dir); err != nil {
		return err
	}
	if newDir {
		return syncDir(filepath.Dir(dir))
	}
	return nil
}
