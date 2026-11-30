package app

import "fmt"

// SlowModeError reports a message sent before the slow mode of its channel lets a member write
// again: Secs is how many seconds are left. (Stub: the red commit; the check comes with the fix.)
type SlowModeError struct{ Secs int }

func (e *SlowModeError) Error() string { return fmt.Sprintf("app: slow mode: %d s", e.Secs) }
