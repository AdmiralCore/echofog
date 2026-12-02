package groups

import (
	"crypto/ed25519"
	"crypto/sha256"
	"testing"

	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// signedGenesis is a genesis the creator signs, whatever its id and start.
func signedGenesis(t *testing.T, id string, salt [16]byte, start []byte) *GroupGenesisManifest {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	var cp types.IdentityPublicKey
	copy(cp[:], pub)
	g := &GroupGenesisManifest{GroupID: id, Title: "Space", Type: GroupTypePrivateGroup, Creator: IDOfKey(cp), CreatorPub: cp,
		CreatedAt: 1, Salt: salt, Start: start}
	copy(g.Signature[:], ed25519.Sign(priv, g.CanonicalHash()))
	return g
}

// The id of a group follows from the start its genesis commits to: the creator cannot sign another
// start under the same id.
func TestAGroupIdFollowsFromItsStart(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	require.NoError(t, err)
	var cp types.IdentityPublicKey
	copy(cp[:], pub)
	salt := [16]byte{7}
	start := sha256.Sum256([]byte("the first roster"))
	id := StartedID(cp, salt, start[:])
	make := func(id string, start []byte) *GroupGenesisManifest {
		g := &GroupGenesisManifest{GroupID: id, Title: "Space", Type: GroupTypePrivateGroup, Creator: IDOfKey(cp), CreatorPub: cp,
			CreatedAt: 1, Salt: salt, Start: start}
		copy(g.Signature[:], ed25519.Sign(priv, g.CanonicalHash()))
		return g
	}
	assert.NoError(t, VerifyGenesis(make(id, start[:])), "the id that follows from the start")

	other := sha256.Sum256([]byte("another first roster"))
	assert.ErrorIs(t, VerifyGenesis(make(id, other[:])), ErrInvalidGenesis, "the same id, another start")
	assert.ErrorIs(t, VerifyGenesis(make(id, nil)), ErrInvalidGenesis, "an id of this form without a start")
	assert.ErrorIs(t, VerifyGenesis(make(id, start[:16])), ErrInvalidGenesis, "a start of the wrong length")
	assert.ErrorIs(t, VerifyGenesis(make(StartedID(cp, [16]byte{8}, start[:]), start[:])), ErrInvalidGenesis, "another salt than the id's")
	assert.NoError(t, VerifyGenesis(signedGenesis(t, "fog_grp_old_form", salt, nil)), "an older group has no start")
}
