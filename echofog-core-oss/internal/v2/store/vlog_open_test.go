package store

import (
	"bytes"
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

// A process killed between creating a value log and giving it its size leaves a .vlog file of no
// bytes, and badger refuses the first open that meets one.

const (
	vlogRecords = 20
	vlogValue   = 100 << 10 // above the threshold: the value lives in the value log
)

func TestTheFirstOpenPassesAnEmptyValueLogAndKeepsEveryRecord(t *testing.T) {
	t.Parallel()

	running := filepath.Join(t.TempDir(), "v2")
	key := testKey(t, 62)
	st := openStore(t, running, key, 0)
	kv := st.Store("t")
	value := func(i int) []byte { return bytes.Repeat([]byte{byte(i + 1)}, vlogValue) }
	for i := range vlogRecords {
		require.NoError(t, kv.Put(fmt.Appendf(nil, "k%05d", i), value(i)))
	}

	// what is on disk when the store is killed while it starts the next value log
	dir := filepath.Join(t.TempDir(), "v2")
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
		if id, ok := strings.CutSuffix(e.Name(), ".vlog"); ok {
			n, err := strconv.Atoi(id)
			require.NoError(t, err)
			require.Greater(t, len(data), vlogRecords*vlogValue, "the values are in the value log")
			last = max(last, n)
		}
	}
	require.Positive(t, last)
	empty := fmt.Sprintf("%06d.vlog", last+1)
	require.NoError(t, os.WriteFile(filepath.Join(dir, empty), nil, 0o600))

	var out lockedBuffer
	reopened, err := Open(Options{Dir: dir, Key: key, Log: slog.New(slog.NewTextHandler(&out, nil))})
	require.NoError(t, err, "the first open")
	t.Cleanup(func() { assert.NoError(t, reopened.Close()) })
	for i := range vlogRecords {
		v, err := reopened.Store("t").Get(fmt.Appendf(nil, "k%05d", i))
		require.NoError(t, err, "record %d", i)
		require.True(t, bytes.Equal(value(i), v), "record %d", i)
	}

	said := out.String()
	assert.Equal(t, 1, strings.Count(said, "empty value log"), said)
	assert.Contains(t, said, empty)
	assert.NotContains(t, said, filepath.Dir(dir), "the line names no path")
}

func TestOnlyTheLastValueLogIsRemovedAndOnlyWhenEmpty(t *testing.T) {
	t.Parallel()

	cases := map[string]struct {
		files   map[string]string
		removed string
	}{
		"the last one is empty":    {map[string]string{"000001.vlog": "", "000002.vlog": "x", "000010.vlog": "", "000009.vlog": "x"}, "000010.vlog"},
		"the last one holds bytes": {map[string]string{"000001.vlog": "", "000002.vlog": "x"}, ""},
		"other files":              {map[string]string{"000003.vlog": "", "000009.mem": "", "000009.sst": "", "notes.vlog": "", "000009.vlog.x": "", "DISCARD": ""}, "000003.vlog"},
		"none":                     {map[string]string{"MANIFEST": ""}, ""},
	}
	for name, c := range cases {
		dir := t.TempDir()
		var want []string
		for f, body := range c.files {
			require.NoError(t, os.WriteFile(filepath.Join(dir, f), []byte(body), 0o600))
			if f != c.removed {
				want = append(want, f)
			}
		}
		var out lockedBuffer
		require.NoError(t, removeEmptyValueLog(dir, slog.New(slog.NewTextHandler(&out, nil))), name)
		entries, err := os.ReadDir(dir)
		require.NoError(t, err)
		var left []string
		for _, e := range entries {
			left = append(left, e.Name())
		}
		assert.ElementsMatch(t, want, left, name)
		lines := 0
		if c.removed != "" {
			lines = 1
		}
		assert.Equal(t, lines, strings.Count(out.String(), "empty value log"), name)
	}

	// a directory of that name is not a value log, and a store opened without a log says nothing
	dir := t.TempDir()
	require.NoError(t, os.Mkdir(filepath.Join(dir, "000007.vlog"), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "000006.vlog"), nil, 0o600))
	require.NoError(t, removeEmptyValueLog(dir, nil))
	assert.DirExists(t, filepath.Join(dir, "000007.vlog"))
	assert.NoFileExists(t, filepath.Join(dir, "000006.vlog"))
}
