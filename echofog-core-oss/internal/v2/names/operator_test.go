package names

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/keys"
)

const day = 24 * time.Hour

// A name the operator removes goes to nobody for 90 days, its former holder included.
func TestAnOperatorRemovesAName(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	require.NoError(t, w.srv.Remove("alice"))
	removedAt := w.now
	require.Empty(t, w.holder("alice"))
	require.Empty(t, w.srv.Search("ali").Names)
	require.Equal(t, StatusTaken, w.claim("alice", "alice").Status)
	require.Equal(t, StatusTaken, w.claim("mallory", "alice").Status)

	raw, err := w.kv.Get([]byte("x/" + Skeleton("alice")))
	require.NoError(t, err)
	name, at, err := OpenRemoval(raw, []keys.AKey{w.key.Public()}, w.now)
	require.NoError(t, err)
	require.Equal(t, "alice", name)
	require.Equal(t, uint64(removedAt.Unix()), at)

	w.pass(91 * day)
	require.Equal(t, StatusOK, w.claim("mallory", "alice").Status)
}

func TestAnOperatorRemovesNothingThatIsNotThere(t *testing.T) {
	w := newWorld(t)
	require.Error(t, w.srv.Remove("alice"))
	require.Equal(t, StatusOK, w.claim("alice", "alice").Status)
	require.NoError(t, w.srv.Remove("alice"))
	require.Error(t, w.srv.Remove("alice"), "removed already")
}

func TestAnOperatorReservesAName(t *testing.T) {
	w := newWorld(t)
	require.NoError(t, w.srv.Reserve("alice"))
	require.Equal(t, StatusReserved, w.claim("alice", "alice").Status)
	w.start() // kept over a restart
	require.Equal(t, StatusReserved, w.claim("alice", "alice").Status)
	require.NoError(t, w.srv.Unreserve("alice"))
	require.Equal(t, StatusOK, w.claim("alice", "alice").Status)

	require.Error(t, w.srv.Reserve("no spaces"))
	require.Error(t, w.srv.Unreserve("echofog"), "built into the server")
	require.Error(t, w.srv.Unreserve("never_reserved"))
}

// A claim that waits in the queue is not given a name reserved meanwhile.
func TestAReservedNameIsNotGivenFromTheQueue(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.QueueAfter = 1 })
	require.Equal(t, StatusOK, w.claim("alice", "alice").Status)
	require.Equal(t, StatusQueued, w.claim("bob", "bobby").Status)
	require.NoError(t, w.srv.Reserve("bobby"))
	w.pass(2 * time.Hour)
	_ = w.srv.Lookup("alice") // any request drains the queue
	require.NoError(t, w.srv.Unreserve("bobby"))
	require.Equal(t, StatusOK, w.claim("carol", "bobby").Status, "the waiting claim was not given the name")
}
