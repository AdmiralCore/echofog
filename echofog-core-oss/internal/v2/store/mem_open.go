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
// Call it only while holding the directory lock: a running store has such a file for a moment.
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

// valueLogExt is the extension of badger's value logs, named by their number.
const valueLogExt = ".vlog"

// removeEmptyValueLog removes the last value log when it holds no bytes: the same defect as with a
// memtable, a process killed between creating the file and giving it its size. badger makes a new
// value log only after the last one is done with, so only the last one can be left so.
// As with a memtable, call it only while holding the directory lock.
func removeEmptyValueLog(dir string, log *slog.Logger) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("store: reading %s: %w", dir, err)
	}
	var last os.DirEntry
	var number uint64
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), valueLogExt)
		if !ok || !e.Type().IsRegular() {
			continue
		}
		if n, err := strconv.ParseUint(id, 10, 32); err == nil && (last == nil || n > number) {
			last, number = e, n
		}
	}
	if last == nil {
		return nil
	}
	if info, err := last.Info(); err != nil || info.Size() > 0 {
		return nil
	}
	// as with a memtable, a file that cannot be removed is left to badger
	if os.Remove(filepath.Join(dir, last.Name())) == nil && log != nil {
		log.Warn("store: removed an empty value log a killed process left", "file", last.Name())
	}
	return nil
}
