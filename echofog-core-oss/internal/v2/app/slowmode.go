package app

import (
	"errors"
	"fmt"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// SlowModeError reports a message sent before the slow mode of its channel lets a member write
// again: Secs is how many seconds are left.
type SlowModeError struct{ Secs int }

func (e *SlowModeError) Error() string { return fmt.Sprintf("app: slow mode: %d s", e.Secs) }

// slowModeOf: the slow-mode refusal in err, if it is one.
func slowModeOf(err error) (*SlowModeError, bool) {
	var se *SlowModeError
	if errors.As(err, &se) {
		return se, true
	}
	return nil, false
}

// slowWait refuses a message to a channel in slow mode until the time since our last one there has
// passed; who may moderate or manage the channel is not held back. The same rule as the protocol-1
// backend: the sender's app keeps to it, the log has no clock everybody trusts.
func (a *App) slowWait(cv Convs, c convlog.Conv, channel string) error {
	return a.slowWaitAlbum(cv, c, channel, "")
}

// slowWaitAlbum is slowWait for a file of the album named album ("" none): an album is one step of slow mode.
func (a *App) slowWaitAlbum(cv Convs, c convlog.Conv, channel, album string) error {
	if c.Kind != convlog.KindGroup {
		return nil
	}
	l := cv.Log()
	var slow uint32
	if channel == "" {
		slow = l.MainChannel(c).SlowSecs
	} else if ch, ok := l.ChannelOf(c, channel); ok {
		slow = ch.SlowSecs
	}
	if slow == 0 {
		return nil
	}
	if r := l.RightsIn(c, l.Self(), channel); r.Moderate || r.Manage {
		return nil
	}
	msgs, _, err := l.HistoryIn(c, channel, "", 50)
	if err != nil {
		return nil
	}
	if album != "" && albumOpen(msgs, album, a.cfg.Clock.Now()) {
		return nil
	}
	for _, m := range msgs { // newest first
		if m.Mine {
			if left := time.Duration(slow)*time.Second - a.cfg.Clock.Now().Sub(time.UnixMilli(m.TS)); left > 0 {
				return &SlowModeError{Secs: int((left + time.Second - 1) / time.Second)} // whole seconds, rounded up
			}
			break
		}
	}
	return nil
}
