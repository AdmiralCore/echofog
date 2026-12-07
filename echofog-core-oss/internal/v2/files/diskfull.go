package files

import (
	"errors"
	"fmt"
)

// asDisk marks the error of a write the system refused for lack of room.
func asDisk(err error) error {
	for _, full := range noRoom {
		if errors.Is(err, full) {
			return fmt.Errorf("%w: %w", ErrDisk, err)
		}
	}
	return err
}
