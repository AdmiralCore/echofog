package node

import (
	"path/filepath"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/stretchr/testify/require"
)

// A second start asks before it opens anything whether the first still has the database.
func TestDirHeldWhileADatabaseIsOpen(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "db")
	require.False(t, DirHeld(dir), "a directory that is not there")
	opts := badger.DefaultOptions(dir)
	opts.Logger = nil
	opts.MemTableSize, opts.ValueLogFileSize = 8<<20, 16<<20
	db, err := badger.Open(opts)
	require.NoError(t, err)
	require.True(t, DirHeld(dir))
	require.NoError(t, db.Close())
	require.False(t, DirHeld(dir))
	db, err = badger.Open(opts)
	require.NoError(t, err, "the question left something behind")
	require.NoError(t, db.Close())
}
