package names

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
)

var errDisk = errors.New("disk")

// A record that cannot be read is not an absent one: nobody takes the name it holds.
func TestADamagedNameRecordNeverFreesTheName(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	require.NoError(t, w.kv.Put([]byte("s/"+Skeleton("alice")), []byte("{")))
	before := w.kv.dump()

	require.Equal(t, StatusRate, w.claim("mallory", "alice").Status)
	require.Equal(t, before, w.kv.dump())
	w.pass(1e9)
	require.Equal(t, StatusRate, w.srv.Lookup("alice").Status)
}

// The account record keeps the newest issued claim: without it an old claim would be taken again.
func TestADamagedAccountRecordRefusesItsAccount(t *testing.T) {
	w := newWorld(t)
	old := w.seal("alice", w.body("alice"))
	require.Equal(t, StatusOK, w.srv.Claim(old).Status)
	require.Equal(t, StatusOK, w.claim("alice", "alice", released).Status)
	require.NoError(t, w.kv.Put([]byte(accountKey(signerOf(t, "alice").Public())), []byte("{")))
	before := w.kv.dump()

	require.Equal(t, StatusRate, w.srv.Claim(old).Status)
	require.Equal(t, StatusRate, w.claim("alice", "bob_the_builder").Status)
	require.Equal(t, before, w.kv.dump())
}

func TestAStoreThatCannotBeReadAnswersNothing(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	w.kv.readErr = errDisk
	require.Equal(t, StatusRate, w.claim("mallory", "alice").Status)
	w.pass(1e9)
	require.Equal(t, StatusRate, w.srv.Lookup("alice").Status)
}

// A failed write is a refusal, and nothing of the change is kept.
func TestAFailedWriteIsRefusedAndKeepsNothing(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	before := w.kv.dump()
	w.kv.writeErr = errDisk

	a := w.claim("bob", "bobby")
	require.Equal(t, StatusRate, a.Status)
	require.Empty(t, a.Record)
	require.NotZero(t, a.RetryAt)
	require.Equal(t, StatusRate, w.claim("alice", "alice").Status, "a renewal that was not kept")
	require.Equal(t, StatusRate, w.claim("alice", "alice", released).Status)
	require.Equal(t, before, w.kv.dump())

	w.kv.writeErr = nil
	require.Equal(t, StatusOK, w.claim("carol", "bobby").Status, "the refused claim holds nothing")
}

// A waiting claim that could not be written is not counted as waiting.
func TestAFailedWriteLeavesTheQueueAsItWas(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.QueueAfter = 1 })
	require.Equal(t, StatusOK, w.claim("alice", "alice").Status)
	w.kv.writeErr = errDisk
	require.Equal(t, StatusRate, w.claim("bob", "bobby").Status)
	w.kv.writeErr = nil
	require.Zero(t, w.srv.queueLen)
	require.Equal(t, StatusQueued, w.claim("bob", "bobby").Status)
}

// Sessions are opened for nothing: a full memory of them must not stop the server for an hour.
func TestAFullSessionMemoryForgetsTheOldest(t *testing.T) {
	var s streams
	sid := func(i int) (b [16]byte) {
		b[0], b[1], b[2] = byte(i), byte(i>>8), byte(i>>16)
		return b
	}
	for i := range maxSessions + 100 {
		_, ok := s.enter(sid(i))
		require.True(t, ok, "session %d", i)
		s.leave()
	}
	_, ok := s.enter(sid(maxSessions + 99))
	require.False(t, ok, "a recent session still has had its one request")
	require.LessOrEqual(t, len(s.served), maxSessions)
}
