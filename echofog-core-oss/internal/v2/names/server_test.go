package names

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/keys"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

const day = 24 * time.Hour

func TestAFindableNameIsFoundAndNoOtherIs(t *testing.T) {
	w := newWorld(t)
	a := w.claim("alice", "alice", findable)
	require.Equal(t, StatusOK, a.Status)
	rec, err := OpenRecord(a.Record, []keys.AKey{w.key.Public()}, w.now)
	require.NoError(t, err)
	assert.Equal(t, uint64(w.now.Unix()), rec.Since)
	require.Equal(t, StatusOK, w.claim("bob", "bob_x").Status)

	assert.Equal(t, "alice", w.holder("alice", "alice"))
	assert.Empty(t, w.holder("bob_x"), "findable is off: not found by the exact name either")
	assert.Empty(t, w.holder("nobody"))
	assert.Empty(t, w.holder("a1ice"), "lookup is by the exact name")

	require.Equal(t, StatusOK, w.claim("alice", "alice").Status, "switching findable off")
	assert.Empty(t, w.holder("alice"))
}

func TestWhatAClaimIsRefusedFor(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice").Status)

	assert.Equal(t, StatusTaken, w.claim("bob", "alice").Status)
	assert.Equal(t, StatusTaken, w.claim("bob", "a1ice").Status, "the same skeleton")
	assert.Equal(t, StatusReserved, w.claim("bob", "ech0fog_team").Status)
	assert.Equal(t, StatusBadName, w.claim("bob", "ab").Status)
	assert.Equal(t, StatusInvalid, w.claim("bob", "bobby", func(b *objpb.NameClaim) { b.Server = make([]byte, 32) }).Status, "made for another server")
	assert.Equal(t, StatusInvalid, w.claim("bob", "bobby", func(b *objpb.NameClaim) { b.Kind = 2 }).Status)
	assert.Equal(t, StatusInvalid, w.claim("bob", "bobby", func(b *objpb.NameClaim) { b.Reach = "echofog://join?v=2" }).Status, "reach without findable")
	assert.Equal(t, StatusOK, w.claim("bob", "bobby", released).Status, "a release is ok also when there is nothing")
	assert.Equal(t, StatusStale, w.claim("bob", "bobby", func(b *objpb.NameClaim) { b.Issued -= 11 * 60 }).Status)
	assert.Equal(t, StatusStale, w.claim("bob", "bobby", func(b *objpb.NameClaim) { b.Issued += 11 * 60 }).Status)
	assert.Equal(t, StatusInvalid, w.srv.Claim([]byte("not an object")).Status)

	b := w.body("bobby")
	raw := w.seal("bob", b)
	require.Equal(t, StatusOK, w.srv.Claim(raw).Status)
	assert.Equal(t, StatusStale, w.srv.Claim(raw).Status, "the same claim twice: issued does not rise")
}

func TestOneNamePerAccountAndOneRenameInThirtyDays(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	require.Equal(t, StatusOK, w.claim("alice", "alisa", findable).Status, "the first rename")
	assert.Empty(t, w.holder("alice"))
	assert.Equal(t, "alice", w.holder("alisa", "alice"))
	assert.Equal(t, StatusTaken, w.claim("bob", "alice").Status, "the old name waits 90 days")

	renamedAt := w.now
	a := w.claim("alice", "third", findable)
	assert.Equal(t, StatusTooSoon, a.Status)
	assert.InDelta(t, renamedAt.Add(30*day).Unix(), int64(a.RetryAt), 5)

	require.Equal(t, StatusOK, w.claim("alice", "alisa", released).Status)
	assert.Equal(t, StatusTooSoon, w.claim("alice", "third").Status, "releasing is no way around the 30 days")
	assert.Equal(t, StatusOK, w.claim("alice", "alisa", findable).Status, "the former holder takes the name back")

	w.pass(31 * day)
	assert.Equal(t, StatusOK, w.claim("alice", "third").Status)
}

func TestAReleasedNameWaitsNinetyDays(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	a := w.claim("alice", "alice", released)
	require.Equal(t, StatusOK, a.Status)
	assert.Empty(t, a.Record)
	assert.Empty(t, w.holder("alice"))

	w.pass(89 * day)
	assert.Equal(t, StatusTaken, w.claim("bob", "a1ice").Status)
	w.pass(2 * day)
	assert.Equal(t, StatusOK, w.claim("bob", "a1ice").Status)
}

func TestANameIsHeldHalfAYearFromItsNewestClaim(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	w.pass(170 * day)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status, "a renewal")
	w.pass(170 * day)
	assert.Equal(t, "alice", w.holder("alice", "alice"))

	w.pass(11 * day)
	assert.Empty(t, w.holder("alice"), "expired")
	assert.Equal(t, StatusTaken, w.claim("bob", "alice").Status)
	w.pass(90 * day)
	assert.Equal(t, StatusOK, w.claim("bob", "alice").Status)
}

func TestAnOldClaimDoesNotBringANameBack(t *testing.T) {
	w := newWorld(t)
	first := w.seal("alice", w.body("alice"))
	require.Equal(t, StatusOK, w.srv.Claim(first).Status)
	require.Equal(t, StatusOK, w.claim("alice", "alice", released).Status)
	assert.Equal(t, StatusStale, w.srv.Claim(first).Status)

	second := w.seal("alice", w.body("alice"))
	require.Equal(t, StatusOK, w.srv.Claim(second).Status)
	require.NoError(t, w.srv.Remove("alice"))
	assert.Equal(t, StatusStale, w.srv.Claim(second).Status, "removed by the operator")
}

func TestTheServerKeepsItsNamesAndQueueOverARestart(t *testing.T) {
	small := func(c *Config) { c.QueueAfter = 1 }
	w := newWorld(t, small)
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	waiting := w.seal("bob", w.body("bobby"))
	require.Equal(t, StatusQueued, w.srv.Claim(waiting).Status)

	w.start(small)
	assert.Equal(t, "alice", w.holder("alice", "alice"))
	assert.Equal(t, StatusTaken, w.claim("carol", "bobby").Status)
	w.pass(2 * time.Hour)
	assert.Equal(t, StatusOK, w.srv.Claim(waiting).Status)
}

func TestOverTheHourlyBoundAClaimWaitsInTheQueue(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.QueueAfter, c.QueueCap = 2, 1 })
	require.Equal(t, StatusOK, w.claim("a", "first").Status)
	require.Equal(t, StatusOK, w.claim("b", "second").Status)

	b := w.body("third")
	b.Findable = true
	waiting := w.seal("c", b)
	a := w.srv.Claim(waiting)
	require.Equal(t, StatusQueued, a.Status)
	assert.Greater(t, a.RetryAt, uint64(w.now.Unix()))
	assert.Equal(t, StatusQueued, w.srv.Claim(waiting).Status, "the same claim again")
	assert.Equal(t, StatusTaken, w.claim("d", "third").Status, "the name is held for the one waiting")
	assert.Equal(t, StatusRate, w.claim("d", "fourth").Status, "the queue is full")
	assert.Empty(t, w.holder("third"))
	assert.Equal(t, StatusOK, w.claim("a", "first", findable).Status, "renewals are not queued")

	w.pass(61 * time.Minute)
	assert.Equal(t, "c", w.holder("third", "c"), "taken from the queue")
	a = w.srv.Claim(waiting)
	require.Equal(t, StatusOK, a.Status, "past the ten minutes: the same claim is still answered")
	require.NotEmpty(t, a.Record)

	require.Equal(t, StatusOK, w.claim("c", "third", released).Status)
	assert.Equal(t, StatusStale, w.srv.Claim(waiting).Status, "replaced since: nothing is taken anew")
	assert.Empty(t, w.holder("third"))
}

func TestANewClaimReplacesTheOneWaiting(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.QueueAfter = 1 })
	require.Equal(t, StatusOK, w.claim("a", "first").Status)
	old := w.seal("b", w.body("wanted"))
	require.Equal(t, StatusQueued, w.srv.Claim(old).Status)
	require.Equal(t, StatusQueued, w.claim("b", "rather_this").Status)

	assert.Equal(t, StatusStale, w.srv.Claim(old).Status)
	w.pass(2 * time.Hour)
	assert.Equal(t, StatusTaken, w.claim("c", "rather_this").Status)
	w.pass(2 * time.Hour)
	assert.Equal(t, StatusOK, w.claim("d", "wanted").Status, "the replaced one no longer holds its name")
}

func TestAClaimWaitsADayAtMost(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.QueueAfter = 1 })
	require.Equal(t, StatusOK, w.claim("a", "first").Status)
	waiting := w.seal("b", w.body("wanted"))
	require.Equal(t, StatusQueued, w.srv.Claim(waiting).Status)
	w.pass(25 * time.Hour)
	assert.Equal(t, StatusStale, w.srv.Claim(waiting).Status)
	assert.Equal(t, StatusOK, w.claim("c", "wanted").Status)
}

func TestSearchAnswersTwentyFindableNamesInOrder(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.PerSecond = 1000 })
	for i := 24; i >= 0; i-- {
		require.Equal(t, StatusOK, w.claim(fmt.Sprint("u", i), fmt.Sprintf("kim%02d", i), findable).Status)
	}
	require.Equal(t, StatusOK, w.claim("quiet", "kim_quiet").Status)
	require.Equal(t, StatusOK, w.claim("other", "kolya", findable).Status)

	f := w.srv.Search("kim")
	require.Equal(t, StatusOK, f.Status)
	require.Len(t, f.Names, 20)
	assert.Equal(t, "kim00", f.Names[0])
	assert.Equal(t, "kim19", f.Names[19])
	assert.True(t, f.More)

	f = w.srv.Search("kim2")
	assert.Equal(t, []string{"kim20", "kim21", "kim22", "kim23", "kim24"}, f.Names)
	assert.False(t, f.More)
	assert.Empty(t, w.srv.Search("ki").Names, "three characters at least")
	assert.Empty(t, w.srv.Search("kim_").Names, "the one who is not findable")
}

func TestLookupsOverTheBoundAreNotAnsweredAsNotFound(t *testing.T) {
	w := newWorld(t, func(c *Config) { c.PerSecond = 2 })
	require.Equal(t, StatusOK, w.claim("alice", "alice", findable).Status)
	w.pass(time.Second)
	require.Equal(t, StatusOK, w.srv.Lookup("alice").Status)
	require.Equal(t, StatusOK, w.srv.Search("ali").Status)

	a := w.srv.Lookup("alice")
	assert.Equal(t, StatusRate, a.Status)
	assert.Greater(t, a.RetryAt, uint64(w.now.Unix()))
	assert.Equal(t, StatusRate, w.srv.Search("ali").Status)
	w.pass(time.Second)
	assert.Equal(t, StatusOK, w.srv.Lookup("alice").Status)
}

func TestARenewalCostsLessThanANewName(t *testing.T) {
	w := newWorld(t)
	require.Equal(t, StatusOK, w.claim("alice", "alice").Status)
	assert.Equal(t, uint32(12), w.srv.BitsFor(w.seal("alice", w.body("alice"))))
	assert.Equal(t, uint32(22), w.srv.BitsFor(w.seal("alice", w.body("alisa"))), "a rename")
	assert.Equal(t, uint32(22), w.srv.BitsFor(w.seal("bob", w.body("bobby"))))
	assert.Equal(t, uint32(22), w.srv.ClaimBits())
}
