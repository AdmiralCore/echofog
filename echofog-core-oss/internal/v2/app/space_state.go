package app

import (
	"context"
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

// waitLetBack waits for the answer of the maker of a link: the lifting of a ban does not reach the banned,
// so only the maker's hand-over says that it stands no longer. It reports whether we take part again.
func (a *App) waitLetBack(ctx context.Context, cv Convs, c convlog.Conv) bool {
	end := time.NewTimer(banAnswerWait)
	defer end.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if cv.Log().Participant(c, cv.Log().Self()) {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-end.C:
			return false
		case <-tick.C:
		}
	}
}
