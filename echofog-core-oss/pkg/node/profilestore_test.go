package node

import (
	"sync"
	"sync/atomic"
	"testing"

	"github.com/echofog/echofog-core/internal/config"
	"github.com/stretchr/testify/require"
)

func countOpenings(t *testing.T) *atomic.Int32 {
	t.Helper()
	var n atomic.Int32
	prev := opening
	opening = func() { n.Add(1) }
	t.Cleanup(func() { opening = prev })
	return &n
}

// Protocol 2 gives its database up once it has started: nothing opens it again until something needs it, and a stop
// has nothing of it to close.
func TestProtocol2StartsAndStopsWithoutTheDatabase(t *testing.T) {
	n := newModeNode(t, config.ProtocolV2)
	require.NoError(t, n.Start())
	require.Nil(t, n.Storage, "the database is still open after the start")
	opened := countOpenings(t)
	n.Stop()
	require.Zero(t, opened.Load())
	require.Nil(t, n.Storage)
}

// A change of the password opens the database for its own time and closes it: the next opening finds it free.
func TestAChangeOfPasswordOpensTheDatabaseAndClosesIt(t *testing.T) {
	n := newModeNode(t, config.ProtocolV2)
	require.NoError(t, n.Start())
	t.Cleanup(n.Stop)
	opened := countOpenings(t)
	require.NoError(t, n.ChangePassword([]byte("pass123"), []byte("another-pass")))
	require.EqualValues(t, 1, opened.Load())
	require.Nil(t, n.Storage)
	require.Nil(t, n.held.Load())
	require.ErrorIs(t, n.VerifyPassword([]byte("pass123")), ErrWrongPassword)
	require.NoError(t, VerifyProfilePassword(n.Cfg, []byte("another-pass")), "the database was left open")
}

// Two operations at once take turns: the database cannot be opened twice, so either would fail otherwise.
func TestOperationsOnTheDatabaseTakeTurns(t *testing.T) {
	n := newModeNode(t, config.ProtocolV2)
	require.NoError(t, n.Start())
	t.Cleanup(n.Stop)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 4 {
		wg.Add(2)
		go func() { defer wg.Done(); errs <- n.VerifyPassword([]byte("pass123")) }()
		go func() {
			defer wg.Done()
			_, err := n.TonRecoveryPhrase([]byte("pass123"))
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		require.NoError(t, err)
	}
}
