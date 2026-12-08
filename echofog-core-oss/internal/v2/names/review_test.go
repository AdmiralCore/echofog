package names

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/keys"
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

// A contact link under a name names relays of the list. Today only the node ID is compared: the key and the
// addresses beside it are the publisher's own, and a searcher who lacks that relay's card dials them.
func TestReachCannotNameAnAddressOfItsOwnForAListedRelay(t *testing.T) {
	t.Skip("open (SEC-REVIEW-NAMES 1), taken by NAMES-CLIENT part 2: the app takes the cards of relays from the list or the DHT only")
	w := newWorld(t, func(c *Config) { c.IsRelay = func(n [32]byte) bool { return n == testRelay } })
	account, err := identity.FromMnemonic(mnemonicA, "")
	require.NoError(t, err)
	// reachLink puts a key and an address of its own beside the node ID of testRelay
	link := reachLink(t, account, w.now)
	var raw []byte
	require.NoError(t, account.WithSigner(func(s *keys.Signer) error {
		raw, err = SealClaim(s, &objpb.NameClaim{Kind: KindOfficial, Name: "alice", Findable: true, Reach: link,
			Issued: uint64(w.now.Unix()), Server: w.device[:]})
		return err
	}))
	assert.Equal(t, StatusInvalid, w.srv.Claim(raw).Status)
}

// A renewal costs 12 bits and writes up to 16 KiB: the server takes only so many of them in a second.
func TestRenewalsHaveABoundPerSecond(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.PerSecond = 2 })
	require.Equal(t, StatusOK, w.claim("a", "alice").Status)
	first := w.body("alice")
	renew := func(n uint64) Answer {
		return w.srv.Claim(w.seal("a", &objpb.NameClaim{Kind: KindOfficial, Name: "alice", Issued: first.GetIssued() + n, Server: w.device[:]}))
	}
	assert.Equal(t, StatusOK, renew(0).Status)
	assert.Equal(t, StatusOK, renew(1).Status)
	over := renew(2)
	assert.Equal(t, StatusRate, over.Status)
	assert.Equal(t, uint64(w.now.Unix()+1), over.RetryAt)
	w.pass(time.Second)
	assert.Equal(t, StatusOK, renew(2).Status, "the refused claim was not taken, so the same one is")
}
