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

	"github.com/echofog/echofog-core/internal/protection/core/identity"
)

// The database of protocol 1 after the root has moved to its file (identityfile.go). Protocol 2
// has no use for it, but an older build run again has nothing else: while the file is still a copy
// of the record, what that build wrote since is taken over, and the database goes only after a few
// starts, or at once when the password changes. It is never removed unless the file is sound.

const (
	removingExt   = ".removing" // beside the root file: the removal is under way, finish it
	startsExt     = ".starts"   // beside the root file: how many starts have left the database in place
	startsKept    = 3           // the start that removes it
	receivedName  = "downloads" // received files, where there was no home folder to put them in
	movedPrefix   = "v1-"       // for a received file whose name is taken already
	repairPattern = ".backup-*" // the copies a repair of the database makes beside it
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

// openForLogin settles what is left of the old database, then opens it if the login needs it:
// protocol 1 always, protocol 2 only while the profile has no sound root file.
func (n *Node) openForLogin() error {
	n.settleOldDatabase()
	if n.Cfg.IsV2() && n.rootFileSound() {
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

// settleOldDatabase finishes a removal that was cut short and takes over what an older build sealed
// since the root was copied. A failure leaves things as they are for the next start.
func (n *Node) settleOldDatabase() {
	n.profileMu.Lock()
	defer n.profileMu.Unlock()
	path := rootFilePath(n.Cfg)
	if exists(path + removingExt) {
		if err := n.removeOldDatabase(); err != nil {
			n.Logger.Warn("The old database could not be removed yet", "err", err)
		}
		return
	}
	file, err := identity.ReadRootFile(path)
	if err != nil || !identity.IsCopiedRootFile(file) || !n.hasDatabase() {
		return
	}
	if err := n.takeOverRecord(file); err != nil {
		n.Logger.Warn("The identity record of the database could not be compared with the identity file", "err", err)
	}
}

// takeOverRecord replaces a copied root file whose record has changed: only an older build writes
// the record once there is a file (writeRoot removes it), after a new password or a restore there.
func (n *Node) takeOverRecord(file []byte) error {
	// protocol 1 keeps the database open from here on: opening it twice a login would cost seconds on a slow disk
	if !n.Cfg.IsV2() {
		if err := n.initDB(); err != nil {
			return err
		}
	}
	db := n.Storage
	if db == nil {
		opened, err := n.openDB()
		if err != nil {
			return err
		}
		defer opened.Close()
		db = opened
	}
	db = profileStore{n}.below(db)
	if !db.Exists([]byte(identity.RootRecordKey)) {
		return nil
	}
	record, err := db.Get([]byte(identity.RootRecordKey))
	if err != nil {
		return fmt.Errorf("reading the identity record: %w", err)
	}
	copied, err := identity.RootFileOfRecord(record)
	if err != nil || bytes.Equal(copied, file) {
		return err
	}
	path := rootFilePath(n.Cfg)
	if err := identity.WriteRootFile(path, copied); err != nil {
		return err
	}
	n.Logger.Warn("An older version of the app sealed the identity again; the identity file now follows it")
	return removeIfThere(path + startsExt)
}

// countStart is called when protocol 2 has started: the third such start removes the database.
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

func removeRepairCopies(dir string) error {
	copies, err := filepath.Glob(filepath.Clean(dir) + repairPattern)
	if err != nil {
		return err
	}
	var errs []error
	for _, c := range copies {
		errs = append(errs, os.RemoveAll(c))
	}
	return errors.Join(errs...)
}

func removeIfThere(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
