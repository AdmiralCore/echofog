package node

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/awnumar/memguard"
	"github.com/echofog/echofog-core/internal/protection/core/identity"
)

// The database of protocol 1 after the root has moved to its file (identityfile.go). Protocol 2
// has no use for it, but an older build run again has nothing else: while the file is still a copy
// of the record, what that build wrote since is taken over, and the database goes only after a few
// starts, or at once when the password changes. It is never removed unless the file is sound.

const (
	removingExt  = ".removing" // beside the root file: the removal is under way, finish it
	startsExt    = ".starts"   // beside the root file: how many starts have left the database in place
	startsKept   = 3           // the start that removes it
	receivedName = "downloads" // received files, where there was no home folder to put them in
	movedPrefix  = "v1-"       // for a received file whose name is taken already
	repairCopy   = ".backup-"  // a repair copies the database beside it under its name, this and the time
)

// what badger and its repair keep in a database folder; nothing else there is ours to delete
var (
	databaseNames    = []string{"MANIFEST", "MANIFEST-REWRITE", "KEYREGISTRY", "REWRITE-KEYREGISTRY", "DISCARD", "LOCK"}
	databaseSuffixes = []string{".sst", ".vlog", ".mem", ".broken", ".unwritten"}
)

func exists(path string) bool {
	_, err := os.Stat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

func (n *Node) hasDatabase() bool {
	return exists(filepath.Join(n.Cfg.Storage.DatabasePath, "MANIFEST"))
}

// rootFileSound says that the profile has a root file this build reads.
func (n *Node) rootFileSound() bool {
	data, err := identity.ReadRootFile(rootFilePath(n.Cfg))
	return err == nil && identity.CheckRootFile(data) == nil
}

// openForLogin finishes a removal that was cut short, then opens the database if the login needs
// it: protocol 1 always; protocol 2 only while the profile has no sound root file, and never to
// make one where there is none.
func (n *Node) openForLogin() error {
	n.finishRemoval()
	if n.Cfg.IsV2() && (n.rootFileSound() || !n.hasDatabase()) {
		return nil
	}
	return n.initDB()
}

// openForNewProfile opens the database for protocol 1 alone: a new profile of protocol 2 is its
// root file and nothing of protocol 1.
func (n *Node) openForNewProfile() error {
	if n.Cfg.IsV2() {
		return nil
	}
	return n.initDB()
}

// finishRemoval carries out a removal of the old database that was cut short.
func (n *Node) finishRemoval() {
	n.profileMu.Lock()
	defer n.profileMu.Unlock()
	if !exists(rootFilePath(n.Cfg) + removingExt) {
		return
	}
	if err := n.removeOldDatabase(); err != nil {
		n.Logger.Warn("The old database could not be removed yet", "err", err)
	}
}

// takeOverRecord is run at a login, before the root is read: it replaces a copied root file whose
// record has changed and opens with what was given. Only an older build writes the record once
// there is a file (writeRoot removes it), after a new password or a restore there. unlockKey gives
// what the login's password becomes for the record. The error says why a differing record stayed.
func (n *Node) takeOverRecord(unlockKey func(record []byte) ([]byte, error)) error {
	n.profileMu.Lock()
	defer n.profileMu.Unlock()
	return n.compareRecord(unlockKey)
}

// warnRecordLeft is for a login that has succeeded: a mistyped password must not repeat it.
func (n *Node) warnRecordLeft(why error) {
	if why != nil {
		n.Logger.Warn("The identity record of the database differs from the identity file and was not taken over", "err", why)
	}
}

func (n *Node) compareRecord(unlockKey func([]byte) ([]byte, error)) error {
	path := rootFilePath(n.Cfg)
	file, err := identity.ReadRootFile(path)
	if err != nil || !identity.IsCopiedRootFile(file) || !n.hasDatabase() {
		return nil // no copy to compare: reading the root deals with a file that does not read
	}
	record, err := n.databaseRecord()
	if err != nil || record == nil {
		return err
	}
	copied, err := identity.RootFileOfRecord(record)
	if err != nil || bytes.Equal(copied, file) {
		return err
	}
	// the two differ: the database may hold the newer one, so it is not counted towards removal
	if err := removeIfThere(path + startsExt); err != nil {
		return err
	}
	key, err := unlockKey(record)
	if err != nil {
		return err
	}
	defer memguard.WipeBytes(key)
	proved, err := identity.CopyRoot(record, key)
	if err != nil {
		return err
	}
	if err := identity.WriteRootFile(path, proved); err != nil {
		return err
	}
	n.Logger.Warn("An older version of the app sealed the identity again; the identity file now follows it")
	return nil
}

// databaseRecord reads the identity record, nil where the database has none, opening the database
// for the time of it if the node does not keep it open.
func (n *Node) databaseRecord() ([]byte, error) {
	db := n.Storage
	if db == nil {
		opened, err := n.openDB()
		if err != nil {
			return nil, err
		}
		defer opened.Close()
		db = opened
	}
	db = profileStore{n}.below(db)
	if !db.Exists([]byte(identity.RootRecordKey)) {
		return nil, nil
	}
	record, err := db.Get([]byte(identity.RootRecordKey))
	if err != nil {
		return nil, fmt.Errorf("reading the identity record: %w", err)
	}
	return record, nil
}

// countStart is called when protocol 2 has started: the third such start in a row that found the
// database holding nothing newer than the file removes it.
func (n *Node) countStart() {
	n.profileMu.Lock()
	defer n.profileMu.Unlock()
	if !n.hasDatabase() || !n.rootFileSound() {
		return
	}
	path := rootFilePath(n.Cfg) + startsExt
	starts := 1
	if data, err := os.ReadFile(path); err == nil {
		if before, err := strconv.Atoi(string(data)); err == nil && before > 0 {
			starts = before + 1
		}
	}
	err := os.WriteFile(path, []byte(strconv.Itoa(starts)), 0o600)
	if err == nil && starts >= startsKept {
		err = n.removeOldDatabase()
	}
	if err != nil {
		n.Logger.Warn("The old database stays for now", "err", err)
	}
}

// markRemoval records that the database is to go, so that a stop from here on does not keep it.
func (n *Node) markRemoval() error {
	if err := os.WriteFile(rootFilePath(n.Cfg)+removingExt, nil, 0o600); err != nil {
		return fmt.Errorf("could not note the removal of the old database: %w", err)
	}
	return nil
}

// removeOldDatabase deletes the database of protocol 1 and the copies repairs made of it, keeping
// received files. The caller holds profileMu.
func (n *Node) removeOldDatabase() error {
	dir := n.Cfg.Storage.DatabasePath
	switch {
	case !n.rootFileSound():
		return errors.New("the identity file is not sound: the database may be the only thing that holds the identity")
	case n.Storage != nil || DirHeld(dir):
		return errors.New("the database is open")
	}
	if err := n.markRemoval(); err != nil {
		return err
	}
	if err := n.moveReceived(); err != nil {
		return fmt.Errorf("keeping the received files: %w", err)
	}
	if err := errors.Join(removeDatabaseFiles(dir), removeRepairCopies(dir)); err != nil {
		return err
	}
	_ = os.Remove(dir) // stays if something that is not the database's is in it
	path := rootFilePath(n.Cfg)
	for _, ext := range []string{rootBadExt, ".tmp", startsExt, removingExt} {
		if err := removeIfThere(path + ext); err != nil {
			return err
		}
	}
	n.Logger.Info("The database of the old protocol is removed")
	return nil
}

// moveReceived takes received files out of the database folder into the profile.
func (n *Node) moveReceived() error {
	from := filepath.Join(n.Cfg.Storage.DatabasePath, receivedName)
	to := filepath.Join(filepath.Dir(filepath.Clean(n.Cfg.Storage.DatabasePath)), receivedName)
	if !exists(from) || n.Cfg.Storage.DownloadDir == from {
		return nil
	}
	if !exists(to) {
		return os.Rename(from, to)
	}
	entries, err := os.ReadDir(from)
	if err != nil {
		return err
	}
	for _, e := range entries {
		target := filepath.Join(to, e.Name())
		if exists(target) {
			target = filepath.Join(to, movedPrefix+e.Name())
		}
		if exists(target) {
			continue // better left where it is than written over
		}
		if err := os.Rename(filepath.Join(from, e.Name()), target); err != nil {
			return err
		}
	}
	_ = os.Remove(from)
	return nil
}

func removeDatabaseFiles(dir string) error {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if !e.IsDir() && isDatabaseFile(e.Name()) {
			errs = append(errs, removeIfThere(filepath.Join(dir, e.Name())))
		}
	}
	return errors.Join(errs...)
}

func isDatabaseFile(name string) bool {
	for _, known := range databaseNames {
		if name == known {
			return true
		}
	}
	for _, suffix := range databaseSuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// removeRepairCopies deletes the copies repairs made beside the database. They are found by name,
// not by pattern: a folder of the path may have the signs of one in its name.
func removeRepairCopies(dir string) error {
	dir = filepath.Clean(dir)
	entries, err := os.ReadDir(filepath.Dir(dir))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var errs []error
	for _, e := range entries {
		if e.IsDir() && strings.HasPrefix(e.Name(), filepath.Base(dir)+repairCopy) {
			errs = append(errs, os.RemoveAll(filepath.Join(filepath.Dir(dir), e.Name())))
		}
	}
	return errors.Join(errs...)
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
