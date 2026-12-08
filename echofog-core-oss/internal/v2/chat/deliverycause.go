package chat

import (
	"errors"
	"fmt"
	"io"

	"github.com/echofog/echofog-core/internal/v2/mux"
)

// errRelayStatus is a forwarding relay that answered that it did not reach the mailbox relay.
var errRelayStatus = errors.New("chat: the forwarding relay did not reach the mailbox relay")

// relayCause says in words of our own what stopped a forwarding relay that was not reached. It takes
// nothing of the text of the error, which may hold an address or words of the other end.
func relayCause(err error) string {
	var (
		closed *mux.CloseError
		reset  *mux.ResetError
		dial   interface{ DialClass() string } // a dial that failed names its class
	)
	switch {
	case errors.Is(err, errRelayStatus):
		return "status-unreachable"
	case errors.Is(err, mux.ErrTooManyStreams):
		return "too-many-streams"
	case errors.Is(err, mux.ErrNoPath):
		return "no-path"
	case errors.Is(err, mux.ErrGoingAway):
		return "going-away"
	case errors.Is(err, mux.ErrSessionClosed):
		return "session-closed"
	case errors.Is(err, mux.ErrPathFailed):
		return "path-failed"
	case errors.As(err, &closed):
		return fmt.Sprintf("stream-closed code=%d", closed.Code)
	case errors.As(err, &reset):
		return fmt.Sprintf("stream-reset code=%d", reset.Code)
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
		return "stream-ended"
	case errors.As(err, &dial):
		return "dial-" + dial.DialClass()
	}
	return "other"
}
