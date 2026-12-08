package names

import (
	"bytes"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

func TestARecordCarriesTheClaimOfItsAccount(t *testing.T) {
	now := time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)
	server, alice := signerOf(t, "server"), signerOf(t, "alice")
	claim, err := SealClaim(alice, &objpb.NameClaim{Kind: KindOfficial, Name: "alice", Issued: uint64(now.Unix()), Findable: true, Server: make([]byte, 32)})
	require.NoError(t, err)
	raw, err := SealRecord(server, claim, uint64(now.Unix()), now)
	require.NoError(t, err)

	rec, err := OpenRecord(raw, []keys.AKey{server.Public()}, now.Add(6*24*time.Hour))
	require.NoError(t, err)
	assert.True(t, rec.Claim.Account.Equal(alice.Public()))
	assert.Equal(t, "alice", rec.Claim.Body.GetName())
	assert.Equal(t, uint64(now.Unix()), rec.Checked)

	_, err = OpenRecord(raw, []keys.AKey{server.Public()}, now.Add(8*24*time.Hour))
	assert.Error(t, err, "a record lives 7 days")
	_, err = OpenRecord(raw, []keys.AKey{signerOf(t, "another server").Public()}, now)
	assert.Error(t, err, "a key the list does not name")
	_, err = OpenRecord(raw, []keys.AKey{server.Public()}, now.Add(-5*time.Minute))
	assert.NoError(t, err, "a reader whose clock is a few minutes behind")

	// a server cannot put another name or account into a claim: it is signed by the account
	forged := bytes.Replace(claim, []byte("alice"), []byte("alicf"), 1)
	require.NotEqual(t, claim, forged)
	_, err = SealRecord(server, forged, 1, now)
	assert.Error(t, err)
	body, err := objects.Marshal(&objpb.NameRecord{Claim: forged, Since: 1, Checked: uint64(now.Unix())})
	require.NoError(t, err)
	env, err := objects.Seal(objects.LabelNameRecord, server, uint64(now.Unix()), uint64(now.Add(time.Hour).Unix()), body)
	require.NoError(t, err)
	_, err = OpenRecord(env, []keys.AKey{server.Public()}, now)
	assert.Error(t, err, "a claim that does not verify under the account it names")
}

func TestAClaimLivesAtMostHalfAYear(t *testing.T) {
	alice := signerOf(t, "alice")
	issued := uint64(time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC).Unix())
	raw, err := SealClaim(alice, &objpb.NameClaim{Kind: KindOfficial, Name: "alice", Issued: issued, Server: make([]byte, 32)})
	require.NoError(t, err)
	c, err := OpenClaim(raw)
	require.NoError(t, err)
	assert.Equal(t, issued+180*86400, c.Env.NotAfter)

	long, err := objects.Seal(objects.LabelNameClaim, alice, issued, issued+181*86400, c.Env.Body)
	require.NoError(t, err)
	_, err = OpenClaim(long)
	assert.Error(t, err)
}

func TestSolvedNeedsTheRequestOfThePuzzle(t *testing.T) {
	challenge, request := []byte("challenge"), []byte("alice")
	nonce := Solve(challenge, request, 12)
	assert.True(t, Solved(challenge, request, nonce, 12))
	assert.False(t, Solved([]byte("another"), request, nonce, 12), "another challenge")
	assert.False(t, Solved(challenge, []byte("bob"), nonce, 12), "another request")
	assert.False(t, Solved(challenge, request, nil, 1))
	assert.False(t, Solved(challenge, request, make([]byte, 33), 0), "a nonce of at most 32 bytes")
}

func TestRegistrationBitsFollowTheRate(t *testing.T) {
	for n, want := range map[int]uint32{0: 22, 100: 22, 101: 23, 200: 23, 201: 24, 400: 24, 401: 25, 800: 25, 801: 26, 5000: 26} {
		assert.Equal(t, want, registrationBits(n), "%d new names in the last hour", n)
	}
}
