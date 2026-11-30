// Package bridge is the generic call of the binding: the screens of the app name a method and give
// its arguments as a JSON array, the way the desktop frontend calls its Wails binding.
//
// Only what a Table lists can be called. The list is a map of names to function values, so a name
// that is not in it reaches nothing, whatever the object behind the listed functions offers.
package bridge

import (
	"context"
	"errors"
)

// MaxArgs bounds the argument array of one call.
const MaxArgs = 4 << 20

var (
	// ErrNotAllowed is the refusal of a name that is not listed.
	ErrNotAllowed = errors.New("bridge: the method is not allowed")
	// ErrArguments is the refusal of arguments that do not fit the method; it was not called.
	ErrArguments = errors.New("bridge: bad arguments")
	// ErrPanic stands for a method that panicked.
	ErrPanic = errors.New("bridge: the method failed")
)

// Table is the allow list.
type Table struct{}

// New builds a table of the listed functions.
func New(methods map[string]any) (*Table, error) { return &Table{}, nil }

// Call runs the listed method name. A nil table allows nothing.
func (t *Table) Call(ctx context.Context, name string, args []byte) ([]byte, error) {
	return nil, errors.New("bridge: not implemented")
}
