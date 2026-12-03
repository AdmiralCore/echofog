package app

import (
	"errors"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// bannedHere: this node's own log says the ban stands. A ban is a signature of the log, not a refusal:
// a join by the link always asks the maker, who decides by its current log; this only tells the line.
func bannedHere(cv Convs, c convlog.Conv) bool {
	l := cv.Log()
	for _, x := range l.Banned(c) {
		if x.Peer == l.Self() {
			return true
		}
	}
	return false
}

// ErrRemovedHere: this node's own log says the ban stands, and the maker of the link did not let it back.
var ErrRemovedHere = errors.New("app: removed from this space")

// banAnswerWait is how long a join by a copy that holds a ban waits for the maker's answer.
var banAnswerWait = 6 * time.Second
