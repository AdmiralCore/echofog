package names

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

// A name the operator took away does not come back by a claim that already waited in the queue.
func TestAQueuedClaimDoesNotUndoARemoval(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.QueueAfter = 1 })
	require.Equal(t, StatusOK, w.claim("a", "alice", findable).Status)
	require.Equal(t, StatusOK, w.claim("a", "alice", released).Status)
	require.Equal(t, StatusQueued, w.claim("a", "alice", findable).Status)
	require.NoError(t, w.srv.Remove("alice"))
	w.pass(2 * time.Hour)
	assert.Empty(t, w.holder("alice", "a"))
}

func TestWhatTheOperatorDoesIsWrittenDown(t *testing.T) {
	var log bytes.Buffer
	w := newWorld(t, func(c *Config) { c.Log = slog.New(slog.NewTextHandler(&log, nil)) })
	require.Equal(t, StatusOK, w.claim("a", "alice").Status)
	require.NoError(t, w.srv.Remove("alice"))
	require.NoError(t, w.srv.Reserve("brand"))
	require.NoError(t, w.srv.Unreserve("brand"))
	for _, want := range []string{"do=remove name=alice", "do=reserve name=brand", "do=unreserve name=brand"} {
		assert.Contains(t, log.String(), want)
	}
}

// A record is not used when the claim inside has run out, however fresh the record is.
func TestClientDoesNotTakeAClaimThatRanOut(t *testing.T) {
	w, _, c := newClientWorld(t)
	b := w.body("alice")
	b.Findable = true
	raw := w.seal("a", b)
	w.pass(Term + time.Hour)
	record, err := SealRecord(w.key, raw, b.GetIssued(), w.now)
	require.NoError(t, err)
	primary := ServerLine{Key: w.key.Public(), Device: w.device, Primary: true}
	_, err = c.accept("alice", record, []ServerLine{primary}, primary)
	assert.ErrorIs(t, err, ErrNotFound)
}

// A renewal costs 12 bits and writes up to 16 KiB, so an account gets only so many in an hour. The
// bound is its own: others renewing do not hold it up, and taking oneself out of search is outside it.
func TestRenewalsHaveABoundPerAccount(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("a", "alice").Status)
	require.Equal(t, StatusOK, w.claim("b", "bobby").Status)
	issued := w.body("alice").GetIssued()
	renew := func(who, name string, findable bool) Answer {
		issued++
		return w.srv.Claim(w.seal(who, &objpb.NameClaim{Kind: KindOfficial, Name: name, Findable: findable,
			Issued: issued, Server: w.device[:]}))
	}
	require.Equal(t, StatusOK, renew("a", "alice", true).Status)
	for range renewalsPerHour {
		renew("b", "bobby", false)
	}
	over := renew("b", "bobby", false)
	assert.Equal(t, StatusRate, over.Status)
	assert.Equal(t, uint64(w.now.Add(time.Hour).Unix()), over.RetryAt)
	for range renewalsPerHour - 1 {
		require.Equal(t, StatusOK, renew("a", "alice", true).Status, "another's renewals do not count")
	}
	require.Equal(t, StatusRate, renew("a", "alice", true).Status)
	assert.Equal(t, StatusOK, renew("a", "alice", false).Status, "out of search whatever the count")
	w.pass(time.Hour)
	issued = uint64(w.now.Unix())
	assert.Equal(t, StatusOK, renew("b", "bobby", false).Status)
}
