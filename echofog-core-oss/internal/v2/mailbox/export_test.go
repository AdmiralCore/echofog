package mailbox

import "time"

// SetStreamIdle shortens the idle limit of a service stream for a test; the result puts it back.
func SetStreamIdle(d time.Duration) func() {
	old := streamIdle
	streamIdle = d
	return func() { streamIdle = old }
}
