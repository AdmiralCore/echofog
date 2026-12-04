package chatcrypto

import (
	"errors"

	"github.com/echofog/echofog-core/internal/v2/objects"
)

// ErrNotImplemented marks a declared function that has no body yet.
var ErrNotImplemented = errors.New("chat/crypto: not implemented")

// PersistFunc stores the plaintext of the letter id from device. It is called before the ratchet
// state that opened the letter is saved, so that the text cannot be lost between the two; an error
// leaves the state as it was.
type PersistFunc func(device, id, plain []byte) error

// AcceptPersist is Accept with the plaintext stored through persist before the session is saved.
func (c *Crypto) AcceptPersist(sender *objects.Prekeys, dl *objects.DeviceList, id, init []byte, persist PersistFunc) ([]byte, error) {
	return nil, ErrNotImplemented
}

// DecryptPersist is Decrypt with the plaintext stored through persist before the session is saved.
func (c *Crypto) DecryptPersist(device [32]byte, id, msg []byte, persist PersistFunc) ([]byte, error) {
	return nil, ErrNotImplemented
}
