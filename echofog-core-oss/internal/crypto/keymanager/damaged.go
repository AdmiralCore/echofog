package keymanager

import (
	"errors"
	"fmt"
)

// ErrKeyDamaged is a stored key that does not read. Nobody else holds it, so it is not made anew in silence.
var ErrKeyDamaged = errors.New("a stored key of this device is damaged and cannot be recovered from others")

func damagedKey(name []byte, cause error) error {
	if cause == nil {
		return fmt.Errorf("%w: %s", ErrKeyDamaged, name)
	}
	return fmt.Errorf("%w: %s: %w", ErrKeyDamaged, name, cause)
}
