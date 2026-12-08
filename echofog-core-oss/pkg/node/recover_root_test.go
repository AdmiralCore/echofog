package node

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// MULTIDEVICE-2B-2: a device linked to an account makes its profile from the root of the key tree, and is the same person.
func TestRecoverFromTheRootGivesTheSamePerson(t *testing.T) {
	main := emptyNode(t)
	_, err := main.Register([]byte("first password"), nil)
	require.NoError(t, err)
	want := who(t, main)
	key, chain, err := main.V2Master()
	require.NoError(t, err)
	root := append(append([]byte(nil), key...), chain...)

	linked := emptyNode(t)
	handed := append([]byte(nil), root...)
	require.NoError(t, linked.RecoverFromRoot(handed, []byte("another password")))
	require.Equal(t, want, who(t, linked), "the linked device is not the same person")
	require.Equal(t, make([]byte, 64), handed, "the root of the caller stays in memory")
	require.True(t, linked.IsRegistered())
	// the password of the new profile is its own: it opens the profile, the main device's does not
	require.NoError(t, linked.VerifyPassword([]byte("another password")))
	require.Error(t, linked.VerifyPassword([]byte("first password")))

	// a profile that exists is not replaced
	again := append([]byte(nil), root...)
	require.Error(t, linked.RecoverFromRoot(again, []byte("x")))
	require.Equal(t, make([]byte, 64), again, "a refused root stays in memory")
	// a root of another size is refused, and wiped
	short := []byte("short")
	require.Error(t, emptyNode(t).RecoverFromRoot(short, []byte("x")))
	require.Equal(t, make([]byte, 5), short)
}
