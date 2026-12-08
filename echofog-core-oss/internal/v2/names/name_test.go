package names

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestValid(t *testing.T) {
	for _, ok := range []string{"abc", "a_b", "x9_9", "abcdefghijklmnopqrstuvwxyz012345"} {
		assert.True(t, Valid(ok), ok)
	}
	for _, bad := range []string{"", "ab", "abcdefghijklmnopqrstuvwxyz0123456", "1abc", "_abc", "abc_", "a__b", "Abc", "a-b", "a b", "a.b", "имя", "abс"} {
		assert.False(t, Valid(bad), bad)
	}
}

func TestSkeletonJoinsLookAlikes(t *testing.T) {
	for _, pair := range [][2]string{{"bob", "b0b"}, {"alice", "a1ice"}, {"alice", "allce"}, {"mike", "rnike"}, {"wow", "vvow"}, {"anna_k", "annak"}, {"r_n_a", "ma"}} {
		assert.Equal(t, Skeleton(pair[0]), Skeleton(pair[1]), "%s and %s", pair[0], pair[1])
	}
	assert.NotEqual(t, Skeleton("anna"), Skeleton("hanna"))
}

func TestReserved(t *testing.T) {
	for _, n := range []string{"echofog", "echo_fog", "ech0f0g", "echofog_support", "admin", "adm1n", "root", "rnoderator", "help", "names", "null"} {
		assert.True(t, Reserved(n, nil), n)
	}
	assert.False(t, Reserved("alice", nil))
	assert.False(t, Reserved("administrators_friend", nil), "only the listed names and what starts like echofog")
	assert.True(t, Reserved("a1ice", []string{"alice"}), "what the operator adds is compared by skeleton too")
}
