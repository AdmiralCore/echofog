package convlog

import (
	"fmt"
)

// ErrTooBig is an event that no message of the transport can carry.
var ErrTooBig = fmt.Errorf("%w: the event does not fit a message", ErrBadBody)

// SetSizeLimits tells the log what its transport carries.
func (l *Log) SetSizeLimits(sync, event func(int) bool) {}

// Oversize counts the events the transport cannot carry.
func (l *Log) Oversize() uint64 { return 0 }
