package app

import (
	"errors"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// ErrBanned reports a join to a group this node was banned from, while its own log still says so: a
// link does not bring it in again. A ban that was lifted (the log says so) does not refuse.
var ErrBanned = errors.New("app: banned from the group")

// bannedHere: this node's own log says the ban stands. A ban we heard of may be lifted later; the log
// is the one that knows.
func bannedHere(cv Convs, c convlog.Conv) bool {
	l := cv.Log()
	for _, x := range l.Banned(c) {
		if x.Peer == l.Self() {
			return true
		}
	}
	return false
}
