package identity

import (
	"errors"
	"testing"

	"github.com/dgraph-io/badger/v4"
	"github.com/echofog/echofog-core/internal/storage"
	"github.com/stretchr/testify/require"
)

// cutWrites is a storage whose write transactions do not commit once cut is set.
type cutWrites struct {
	storage.Storage
	cut bool
}

func (c *cutWrites) Set(key, value []byte) error {
	if c.cut {
		return errors.New("the transaction did not commit")
	}
	return c.Storage.Set(key, value)
}

// A password change whose write does not commit leaves the profile open to the old password only.
func TestAnInterruptedResealKeepsTheOldPassword(t *testing.T) {
	db, err := badger.Open(badger.DefaultOptions("").WithInMemory(true).WithLogger(nil))
	require.NoError(t, err)
	st := &cutWrites{Storage: storage.NewBadgerStorage(db)}
	defer st.Close()

	id := NewProtectedIdentity(st)
	_, err = id.GenerateNewIdentity(nil)
	require.NoError(t, err)
	require.NoError(t, id.Save([]byte("right-pass")))
	require.NoError(t, id.Load([]byte("right-pass")))

	st.cut = true
	require.Error(t, id.Save([]byte("new-pass-1")))
	st.cut = false

	require.NoError(t, NewProtectedIdentity(st).Load([]byte("right-pass")))
	require.ErrorIs(t, NewProtectedIdentity(st).Load([]byte("new-pass-1")), ErrInvalidPass)
}
