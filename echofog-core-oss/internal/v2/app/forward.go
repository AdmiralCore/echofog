package app

import (
	"context"
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

var (
	// ErrCannotForward reports a message that is not one to pass on: deleted, a line of the app, a call, a move
	// of a game, or one whose metadata this build cannot carry.
	ErrCannotForward = errors.New("app: this message cannot be forwarded")
	// ErrForwardNotLocal reports a file this node does not hold, or no longer holds as it was.
	ErrForwardNotLocal = errors.New("app: the file is not on this device")
	// ErrForwardTooBig reports metadata with no room left for the forward mark.
	ErrForwardTooBig = errors.New("app: the message is too big to forward")
)

// ChatForward passes the message msgID of src on to dst.
func (a *App) ChatForward(ctx context.Context, src ChatRef, msgID string, dst ChatRef) (convlog.Message, error) {
	return convlog.Message{}, errors.New("app: not implemented")
}
