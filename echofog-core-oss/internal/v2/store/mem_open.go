package store

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// memtableExt is the extension of badger's memtable logs, named by their number.
const memtableExt = ".mem"

// removeEmptyMemtables removes the memtable logs of no bytes. A process killed between creating one
// and giving it its size leaves such a file; badger takes it for one it has just made and fails the
// open (dgraph-io/badger#2207, #2331). It holds no record. Nothing else is touched.
func removeEmptyMemtables(dir string, log *slog.Logger) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("store: reading %s: %w", dir, err)
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), memtableExt)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		if _, err := strconv.ParseUint(id, 10, 32); err != nil {
			continue
		}
		if info, err := e.Info(); err != nil || info.Size() != 0 {
			continue
		}
		// a file that cannot be removed is left to badger, whose open says what is wrong
		if os.Remove(filepath.Join(dir, e.Name())) == nil && log != nil {
			log.Warn("store: removed an empty memtable a killed process left", "file", e.Name())
		}
	}
	return nil
}

// removeEmptyValueLog does nothing yet.
func removeEmptyValueLog(string, *slog.Logger) error { return nil }
