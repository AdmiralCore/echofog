package store

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dgraph-io/badger/v4"
	"github.com/dgraph-io/badger/v4/y"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A compaction that cannot create its output tables must fail: the input tables stay and every key
// is still there after the next open.

const (
	lossRounds   = 3
	lossPerRound = 100
	lossValue    = 16 << 10
	lossKeys     = lossRounds * lossPerRound
)

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// lossOptions are the options of the store with thresholds small enough to compact three tables.
func lossOptions(dir string, level0 int, log *slog.Logger) badger.Options {
	o := badgerOptions(Options{Dir: dir, Log: log})
	o.MemTableSize = 4 << 20
	o.BaseTableSize = 1 << 20 // several output tables from one compaction
	o.ValueThreshold = 32 << 10
	o.NumLevelZeroTables = level0
	o.NumLevelZeroTablesStall = 100
	o.NumCompactors = 2
	return o
}

func countKeys(t *testing.T, db *badger.DB) (n int) {
	t.Helper()
	require.NoError(t, db.View(func(tx *badger.Txn) error {
		it := tx.NewIterator(badger.DefaultIteratorOptions)
		defer it.Close()
		for it.Rewind(); it.Valid(); it.Next() {
			if _, err := it.Item().ValueCopy(nil); err != nil {
				return err
			}
			n++
		}
		return nil
	}))
	return n
}

// threeTables writes lossKeys keys into three tables of level 0 and leaves the database closed.
// The values do not compress: one compaction has to build several tables, as it does with the
// encrypted values of a profile.
func threeTables(t *testing.T, dir string) {
	t.Helper()
	random := rand.NewChaCha8([32]byte{})
	value := make([]byte, lossValue)
	for r := range lossRounds {
		db, err := badger.Open(lossOptions(dir, 50, nil))
		require.NoError(t, err)
		for i := range lossPerRound {
			_, _ = random.Read(value) // never fails
			require.NoError(t, db.Update(func(tx *badger.Txn) error {
				return tx.Set(fmt.Appendf(nil, "secretkey-r%d-%04d", r, i), value)
			}))
		}
		require.NoError(t, db.Close())
	}
}

// takeNames occupies the names of the next count tables, so that creating them fails.
func takeNames(t *testing.T, dir string, count int) (made []string) {
	t.Helper()
	last := 0
	existing, err := filepath.Glob(filepath.Join(dir, "*.sst"))
	require.NoError(t, err)
	for _, name := range existing {
		var id int
		_, err := fmt.Sscanf(filepath.Base(name), "%d.sst", &id)
		require.NoError(t, err)
		last = max(last, id)
	}
	for id := last + 1; id <= last+count; id++ {
		name := filepath.Join(dir, fmt.Sprintf("%06d.sst", id))
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue // the compaction was faster
		}
		require.NoError(t, err)
		require.NoError(t, f.Close())
		made = append(made, name)
	}
	return made
}

func level0(db *badger.DB) (n int) {
	for _, t := range db.Tables() {
		if t.Level == 0 {
			n++
		}
	}
	return n
}

// breakCompaction opens a database whose three tables are due for compaction, occupies the next
// taken names and returns the key counts while it runs and after the next open.
func breakCompaction(t *testing.T, taken int, log *slog.Logger) (running, reopened int) {
	t.Helper()
	dir := t.TempDir()
	threeTables(t, dir)

	db, err := badger.Open(lossOptions(dir, 2, log))
	require.NoError(t, err)
	made := takeNames(t, dir, taken)
	// the compactors start after a random delay of up to a second
	for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && level0(db) > 0; {
		time.Sleep(50 * time.Millisecond)
	}
	time.Sleep(300 * time.Millisecond)
	running = countKeys(t, db)
	require.NoError(t, db.Close())
	for _, name := range made {
		if info, err := os.Stat(name); err == nil && info.Size() == 0 {
			require.NoError(t, os.Remove(name))
		}
	}
	db, err = badger.Open(lossOptions(dir, 50, nil))
	require.NoError(t, err)
	reopened = countKeys(t, db)
	require.NoError(t, db.Close())
	return running, reopened
}

func TestCompactionThatCannotCreateTablesLosesNothing(t *testing.T) {
	var out lockedBuffer
	running, reopened := breakCompaction(t, 200, slog.New(slog.NewTextHandler(&out, nil)))
	assert.Equal(t, lossKeys, running, "keys while the fault lasts")
	assert.Equal(t, lossKeys, reopened, "keys after the next open")

	// badger repeats a failing compaction many times a second: one line, with the cause, and
	// nothing of the keys, the values or the place of the profile
	said := out.String()
	assert.Equal(t, 1, strings.Count(said, "store: compaction failed"), "log: %.600s", said)
	assert.Contains(t, said, "exists")
	assert.NotContains(t, said, ".sst")
	assert.NotContains(t, said, "secretkey")
	assert.NotContains(t, said, fmt.Sprintf("%x", "secretkey"))
	assert.Less(t, len(said), 400)
}

// A short fault: only the first output table cannot be created, the later ones can. The error must
// survive the rest of the compaction.
func TestCompactionWithOneFailedTableLosesNothing(t *testing.T) {
	for round := range 8 {
		running, reopened := breakCompaction(t, 1, nil)
		require.Equal(t, lossKeys, running, "round %d: keys right after the fault", round)
		require.Equal(t, lossKeys, reopened, "round %d: keys after the next open", round)
	}
}

// A compaction with several output tables starts the next builder through Do, which can pick up the
// error of an earlier one. Finish decides whether the input tables are deleted and must still see it.
func TestThrottleKeepsAnErrorThatDoHandedOut(t *testing.T) {
	failed := errors.New("no table")
	th := y.NewThrottle(2)
	require.NoError(t, th.Do())
	th.Done(failed)
	var handed error
	for range 1000 { // Do picks at random between a free place and the waiting error
		if handed = th.Do(); handed != nil {
			break
		}
		th.Done(nil)
	}
	require.ErrorIs(t, handed, failed)
	require.ErrorIs(t, th.Finish(), failed)
}

// More builders fail than the throttle has places, and nobody reads the errors before Finish.
func TestThrottleDoesNotBlockOnManyErrors(t *testing.T) {
	failed := errors.New("no table")
	th := y.NewThrottle(2)
	done := make(chan error, 1)
	go func() {
		for workers := 0; workers < 100; {
			if th.Do() == nil { // an error handed out instead of a place: no worker
				th.Done(failed)
				workers++
			}
		}
		done <- th.Finish()
	}()
	select {
	case err := <-done:
		require.ErrorIs(t, err, failed)
	case <-time.After(10 * time.Second):
		t.Fatal("the throttle is stuck")
	}
}
