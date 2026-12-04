package store

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A process killed between creating a memtable and giving it its size leaves a .mem file of no
// bytes, and badger refuses the first open that meets one.

const memRecords = 200

// killedStore is what is on disk when a store with memRecords records is killed while it starts the
// next memtable: the files as they are while it runs, and the empty file with the next number.
func killedStore(t *testing.T, seed byte) (dir, empty string, opts Options) {
	t.Helper()
	running := filepath.Join(t.TempDir(), "v2")
	key := testKey(t, seed)
	st := openStore(t, running, key, 0)
	kv := st.Store("t")
	for i := range memRecords {
		require.NoError(t, kv.Put(fmt.Appendf(nil, "k%05d", i), fmt.Appendf(nil, "record %d", i)))
	}

	dir = filepath.Join(t.TempDir(), "v2")
	require.NoError(t, os.MkdirAll(dir, 0o700))
	entries, err := os.ReadDir(running)
	require.NoError(t, err)
	last := 0
	for _, e := range entries {
		if e.Name() == "LOCK" {
			continue // the lock dies with the process
		}
		data, err := os.ReadFile(filepath.Join(running, e.Name()))
		require.NoError(t, err)
		require.NoError(t, os.WriteFile(filepath.Join(dir, e.Name()), data, 0o600))
		if id, ok := strings.CutSuffix(e.Name(), ".mem"); ok {
			n, err := strconv.Atoi(id)
			require.NoError(t, err)
			require.NotEmpty(t, data)
			last = max(last, n)
		}
	}
	require.Positive(t, last, "the records are in a memtable on disk")
	empty = fmt.Sprintf("%05d.mem", last+1)
	require.NoError(t, os.WriteFile(filepath.Join(dir, empty), nil, 0o600))
	return dir, empty, Options{Dir: dir, Key: key}
}

func TestTheFirstOpenPassesAnEmptyMemtableAndKeepsEveryRecord(t *testing.T) {
	t.Parallel()

	dir, empty, opts := killedStore(t, 61)
	var out lockedBuffer
	opts.Log = slog.New(slog.NewTextHandler(&out, nil))

	st, err := Open(opts)
	require.NoError(t, err, "the first open")
	t.Cleanup(func() { assert.NoError(t, st.Close()) })
	kv := st.Store("t")
	for i := range memRecords {
		v, err := kv.Get(fmt.Appendf(nil, "k%05d", i))
		require.NoError(t, err, "record %d", i)
		require.Equal(t, fmt.Sprintf("record %d", i), string(v))
	}

	said := out.String()
	assert.Equal(t, 1, strings.Count(said, "empty memtable"), said)
	assert.Contains(t, said, empty)
	assert.NotContains(t, said, filepath.Dir(dir), "the line names no path")
}

func TestOnlyEmptyMemtablesAreRemoved(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	files := map[string]string{
		"00001.mem":   "x",
		"00002.mem":   "",
		"00003.mem":   "",
		"000001.vlog": "",
		"000002.sst":  "",
		"MANIFEST":    "",
		"notes.mem":   "",
		"00004.mem.x": "",
	}
	for name, body := range files {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600))
	}
	require.NoError(t, os.Mkdir(filepath.Join(dir, "00005.mem"), 0o700))
	var out lockedBuffer

	require.NoError(t, removeEmptyMemtables(dir, slog.New(slog.NewTextHandler(&out, nil))))

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	assert.ElementsMatch(t, []string{"00001.mem", "000001.vlog", "000002.sst", "MANIFEST", "notes.mem", "00004.mem.x", "00005.mem"}, left)
	assert.Equal(t, 2, strings.Count(out.String(), "empty memtable"), out.String())

	// a store opened without a log removes them in silence
	require.NoError(t, os.WriteFile(filepath.Join(dir, "00006.mem"), nil, 0o600))
	require.NoError(t, removeEmptyMemtables(dir, nil))
	assert.NoFileExists(t, filepath.Join(dir, "00006.mem"))
}
