package names

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/v2/keys"
	objpb "github.com/echofog/echofog-core/internal/v2/objects/pb"
)

type puzzleVector struct {
	Challenge string `json:"challenge"`
	Request   string `json:"request"`
	Bits      uint32 `json:"bits"`
	Nonce     string `json:"nonce"`
}

// The bytes a client on another platform has to produce and read.
func TestVectors(t *testing.T) {
	raw, err := os.ReadFile("../../../../docs/protocol/v2/vectors/names.json")
	require.NoError(t, err)
	var v struct {
		Seeds        map[string]string `json:"seeds"`
		Now          uint64            `json:"now"`
		ServerDevice string            `json:"server_device"`
		Claim        struct {
			Name     string `json:"name"`
			Findable bool   `json:"findable"`
			Bytes    string `json:"bytes"`
		} `json:"claim"`
		Record struct {
			Since uint64 `json:"since"`
			Bytes string `json:"bytes"`
		} `json:"record"`
		Puzzles []puzzleVector `json:"puzzles"`
	}
	require.NoError(t, json.Unmarshal(raw, &v))
	unhex := func(s string) []byte {
		b, err := hex.DecodeString(s)
		require.NoError(t, err)
		return b
	}
	signer := func(name string) *keys.Signer {
		seed := sha256.Sum256([]byte("echofog v2 test vector seed: " + name))
		require.Equal(t, hex.EncodeToString(seed[:]), v.Seeds[name])
		s, err := keys.NewEd25519Signer(seed[:])
		require.NoError(t, err)
		return s
	}
	account, server := signer("names-account"), signer("names-server")

	claim, err := SealClaim(account, &objpb.NameClaim{Kind: KindOfficial, Name: v.Claim.Name, Issued: v.Now,
		Findable: v.Claim.Findable, Server: unhex(v.ServerDevice)})
	require.NoError(t, err)
	require.Equal(t, v.Claim.Bytes, hex.EncodeToString(claim))

	rec, err := SealRecord(server, claim, v.Record.Since, time.Unix(int64(v.Now), 0))
	require.NoError(t, err)
	require.Equal(t, v.Record.Bytes, hex.EncodeToString(rec))
	got, err := OpenRecord(unhex(v.Record.Bytes), []keys.AKey{server.Public()}, time.Unix(int64(v.Now), 0))
	require.NoError(t, err)
	require.Equal(t, v.Claim.Name, got.Claim.Body.GetName())

	require.Len(t, v.Puzzles, 2) // a claim and a lookup
	require.Equal(t, v.Claim.Bytes, v.Puzzles[0].Request)
	require.Equal(t, hex.EncodeToString([]byte(v.Claim.Name)), v.Puzzles[1].Request)
	for _, p := range v.Puzzles {
		require.Equal(t, p.Nonce, hex.EncodeToString(Solve(unhex(p.Challenge), unhex(p.Request), p.Bits)))
	}
}
