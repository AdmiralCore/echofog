package node

import (
	"context"
	"errors"
)

// WakeMailbox is a stub: the tests come first.
func (r *Runtime) WakeMailbox() {}

// FetchMailbox is a stub: the tests come first.
func (r *Runtime) FetchMailbox(ctx context.Context) error { return errors.New("not written") }
