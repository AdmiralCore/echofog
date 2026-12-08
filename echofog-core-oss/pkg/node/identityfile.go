package node

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/awnumar/memguard"
	"github.com/echofog/echofog-core/internal/config"
	"github.com/echofog/echofog-core/internal/protection/core/identity"
	"github.com/echofog/echofog-core/internal/storage"
)

// The sealed identity root lives in a file of the profile, not in the database: the database is
// what protocol 2 otherwise has no use for, and a new password written over its record leaves the
// old one, which the old password opens, in its files. A profile of an older build still has the
// record; the first login copies it to the file. The record stays, so the older build still works,
// until a new root is written. What becomes of the database after that is in v1base.go.

const (
	rootFileName = "identity.efk"
	rootBadExt   = ".bad" // a damaged root file is kept beside the one that replaces it
)

// rootFilePath is the root file of cfg's profile: in the profile folder, next to its database
// "db". A database of another name gets a file named after it, so that two of them in one folder
// never share a root.
func rootFilePath(cfg *config.AppConfig) string {
	db := filepath.Clean(cfg.Storage.DatabasePath)
	if filepath.Base(db) == "db" {
		return filepath.Join(filepath.Dir(db), rootFileName)
	}
	return db + "." + rootFileName
}

// ErrKeyDamaged is a profile whose identity file does not read and has nothing to stand in for it.
var ErrKeyDamaged = identity.ErrRootDamaged

// KeyDamaged reports that the identity file of cfg's profile is damaged and that nothing else of
// the profile gives the identity back: no password opens it. A database that is held or has the
// record, and a file of a later version, do not count.
func KeyDamaged(cfg *config.AppConfig) bool {
	data, err := os.ReadFile(rootFilePath(cfg))
	if err != nil || !errors.Is(identity.CheckRootFile(data), identity.ErrRootDamaged) {
		return false
	}
	// any password will do: damage is found before one is used
	return errors.Is(VerifyProfilePassword(cfg, []byte("-")), identity.ErrRootDamaged)
}

// RemoveIdentityFiles deletes the root file of cfg's profile, the copies set aside beside it and
// the remembered unlock: what whoever replaces the profile's identity has to take away along with
// the database, or the old identity goes on being the one that opens.
func RemoveIdentityFiles(cfg *config.AppConfig) error {
	path := rootFilePath(cfg)
	for _, p := range []string{path, path + rootBadExt, path + ".tmp", path + startsExt, path + removingExt} {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("removing the identity file: %w", err)
		}
	}
	if err := removeRepairCopies(cfg.Storage.DatabasePath); err != nil {
		return fmt.Errorf("removing the copies of the old identity: %w", err)
	}
	return ForgetUnlock(cfg)
}

// readRoot gives the identity its sealed root: the file, or the record of the database where there
// is no file yet or the file is damaged. db is nil while the database is closed.
func (n *Node) readRoot(db storage.Storage) ([]byte, error) {
	path := rootFilePath(n.Cfg)
	data, err := identity.ReadRootFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		if db == nil {
			return nil, errProfileClosed
		}
		return db.Get([]byte(identity.RootRecordKey))
	}
	if err != nil {
		return nil, fmt.Errorf("reading the identity file: %w", err)
	}
	damaged := identity.CheckRootFile(data)
	if damaged == nil {
		return data, nil
	}
	// a file of a newer build is not damaged, and with no record there is nothing to put in its place
	if !errors.Is(damaged, identity.ErrRootDamaged) || db == nil || !db.Exists([]byte(identity.RootRecordKey)) {
		return nil, damaged
	}
	if err := os.Rename(path, path+rootBadExt); err != nil {
		return nil, errors.Join(damaged, err)
	}
	n.Logger.Warn("The identity file is damaged; it is set aside and made again from the database", "kept_as", path+rootBadExt)
	return db.Get([]byte(identity.RootRecordKey))
}

// writeRoot keeps a newly sealed root in the file and drops what would go on opening to the old
// password: the record of the database, a damaged file set aside and the copies repairs made.
func (n *Node) writeRoot(db storage.Storage, data []byte) error {
	path := rootFilePath(n.Cfg)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("the profile folder: %w", err)
	}
	if err := identity.WriteRootFile(path, data); err != nil {
		return err
	}
	// the new root is in place: failures from here on must not read as a password that did not change
	if err := errors.Join(removeIfThere(path+rootBadExt), removeRepairCopies(n.Cfg.Storage.DatabasePath)); err != nil {
		n.Logger.Warn("A copy of the old identity could not be removed", "err", err)
	}
	if db == nil || !db.Exists([]byte(identity.RootRecordKey)) {
		return nil
	}
	if err := db.Delete([]byte(identity.RootRecordKey)); err != nil {
		n.Logger.Warn("The old identity record could not be removed from the database", "err", err)
	}
	return nil
}

// moveRootToFile copies the record of an older build to the root file, once the profile has
// opened. unlockKey gives what opens it and is only called when there is something to copy. A move
// that fails leaves the record in use, and the next login tries again.
func (n *Node) moveRootToFile(unlockKey func() ([]byte, error)) {
	if err := n.copyRootRecord(unlockKey); err != nil {
		n.Logger.Warn("The identity could not be moved to its file; it stays in the database for now", "err", err)
	}
}

func (n *Node) copyRootRecord(unlockKey func() ([]byte, error)) error {
	path := rootFilePath(n.Cfg)
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		return err // nil: the file is there already
	}
	db := profileStore{n}.db()
	if db == nil || !db.Exists([]byte(identity.RootRecordKey)) {
		return nil
	}
	record, err := db.Get([]byte(identity.RootRecordKey))
	if err != nil {
		return fmt.Errorf("reading the identity record: %w", err)
	}
	key, err := unlockKey()
	if err != nil {
		return err
	}
	defer memguard.WipeBytes(key)
	data, err := identity.CopyRoot(record, key)
	if err != nil {
		return err
	}
	return identity.WriteRootFile(path, data)
}
