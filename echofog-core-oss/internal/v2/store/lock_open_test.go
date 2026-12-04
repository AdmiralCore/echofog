package store

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A running store creates a memtable or a value log with no bytes and gives it its size a moment
// later. Only the holder of the directory lock may take such a file for the remains of a killed one.

// emptyFiles are the files of no bytes a running store has for a moment while it makes them.
var emptyFiles = []string{"00099.mem", "000099.vlog"}

// runningStore is an open store with records, with the empty files it would have in that moment.
func runningStore(t *testing.T, seed byte, records int) (*Store, Options) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "v2")
	key := testKey(t, seed)
	st := openStore(t, dir, key, 0)
	putRecords(t, st, 0, records)
	for _, name := range emptyFiles {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o600))
	}
	return st, Options{Dir: dir, Key: key}
}

func putRecords(t *testing.T, st *Store, from, to int) {
	t.Helper()
	kv := st.Store("t")
	for i := from; i < to; i++ {
		require.NoError(t, kv.Put(fmt.Appendf(nil, "k%05d", i), fmt.Appendf(nil, "record %d", i)))
	}
}

// filesOf is every file of a directory with its size.
func filesOf(t *testing.T, dir string) map[string]int64 {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	out := map[string]int64{}
	for _, e := range entries {
		info, err := e.Info()
		require.NoError(t, err)
		out[e.Name()] = info.Size()
	}
	return out
}

func TestASecondOpenOfARunningStoreChangesNothing(t *testing.T) {
	t.Parallel()

	_, opts := runningStore(t, 63, 50)
	var out lockedBuffer
	opts.Log = slog.New(slog.NewTextHandler(&out, nil))
	before := filesOf(t, opts.Dir)

	second, err := Open(opts)
	if err == nil {
		_ = second.Close()
	}
	require.ErrorContains(t, err, "Another process is using this Badger database")
	assert.Equal(t, before, filesOf(t, opts.Dir))
	assert.Empty(t, out.String())
}

func TestARefusedOpenCostsTheRunningStoreNoRecord(t *testing.T) {
	t.Parallel()

	st, opts := runningStore(t, 64, 100)
	second, err := Open(opts)
	if err == nil {
		_ = second.Close()
	}
	require.Error(t, err)
	putRecords(t, st, 100, 200)

	// the running process is killed: what is on disk is all there is
	killed := filepath.Join(t.TempDir(), "v2")
	require.NoError(t, os.MkdirAll(killed, 0o700))
	for name := range filesOf(t, opts.Dir) {
		if name == "LOCK" {
			continue // the lock dies with the process
		}
		data, err := os.ReadFile(filepath.Join(opts.Dir, name))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(killed, name), data, 0o600))
	}
	opts.Dir = killed
	after, err := Open(opts)
	require.NoError(t, err, "the first open after the kill")
	t.Cleanup(func() { assert.NoError(t, after.Close()) })
	for i := range 200 {
		v, err := after.Store("t").Get(fmt.Appendf(nil, "k%05d", i))
		require.NoError(t, err, "record %d", i)
		require.Equal(t, fmt.Sprintf("record %d", i), string(v))
	}
}

// A table a running store is still writing looks like one a killed process left: zeros, or blocks
// with no index yet. The repair of such tables, too, belongs to the holder of the lock.
func TestASecondOpenOfARunningStoreLeavesItsTables(t *testing.T) {
	t.Parallel()

	cases := map[string][]byte{
		"nothing written yet": make([]byte, 4096),
		"no index yet":        append(bytes.Repeat([]byte{7}, 4096), make([]byte, 4096)...),
	}
	seed := byte(65)
	for name, table := range cases {
		_, opts := runningStore(t, seed, 50)
		seed++
		require.NoError(t, os.WriteFile(filepath.Join(opts.Dir, "000999.sst"), table, 0o600))
		var out lockedBuffer
		opts.Log = slog.New(slog.NewTextHandler(&out, nil))
		before := filesOf(t, opts.Dir)

		second, err := Open(opts)
		if err == nil {
			_ = second.Close()
		}
		assert.ErrorContains(t, err, "Another process is using this Badger database", name)
		assert.Equal(t, before, filesOf(t, opts.Dir), name)
		assert.Empty(t, backupsOf(t, opts.Dir), name)
		assert.Empty(t, out.String(), name)
	}
}
