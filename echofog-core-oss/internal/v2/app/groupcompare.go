package app

// A newcomer compares logs with others after its join (docs/protocol/v2/drafts/reach-card.md section
// 7.1). What a space writes between the history a newcomer is handed and its join goes to the members
// of that moment, and the newcomer is none yet; and what is sent may be lost. So it does not rely on
// that: it asks. Nothing here is on the wire beyond the sync of the conversation logs.

import (
	"context"
	mrand "math/rand/v2"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// joinCompareAt is how long after our join the logs are compared: soon, while others may be joining
// too, then less and less often, and then no more. A member that comes up later starts its own
// comparison when the session does.
var joinCompareAt = []time.Duration{time.Second, 3 * time.Second, 7 * time.Second, 15 * time.Second,
	25 * time.Second, 55 * time.Second, 115 * time.Second}

// joinCompareTick is how often what is due is looked for.
const joinCompareTick = 500 * time.Millisecond

type joinedSpace struct {
	at     time.Time
	issuer [32]byte // the account that let us in; zero when the link named none
	next   int      // the first of joinCompareAt still to come
}

type joinCompareState struct {
	mu   sync.Mutex
	due  map[string]*joinedSpace // by group
	stop context.CancelFunc
	done chan struct{}
}

// noteJoined starts the comparisons of a space this node has just become a member of by a link.
func (a *App) noteJoined(group, issuer string) {
	j := &joinedSpace{at: a.cfg.Clock.Now()}
	if p, ok := keyOfHex(issuer); ok {
		j.issuer = p
	}
	a.jc.mu.Lock()
	defer a.jc.mu.Unlock()
	if a.jc.due == nil {
		a.jc.due = map[string]*joinedSpace{}
	}
	a.jc.due[group] = j
}

// dueComparisons takes the spaces whose next comparison is due. Several that are due at once for one
// space count as one.
func (a *App) dueComparisons(now time.Time) map[string][32]byte {
	a.jc.mu.Lock()
	defer a.jc.mu.Unlock()
	out := map[string][32]byte{}
	for group, j := range a.jc.due {
		for j.next < len(joinCompareAt) && !now.Before(j.at.Add(joinCompareAt[j.next])) {
			j.next++
			out[group] = j.issuer
		}
		if j.next == len(joinCompareAt) {
			delete(a.jc.due, group)
		}
	}
	return out
}

// CompareJoinedLogs makes the comparisons that are due: for each space joined a short while ago, with
// the one who let us in and with one more member picked at random, both ways. A member there is no
// way to yet gets it when there is one: it waits in the outbox like anything sent.
func (a *App) CompareJoinedLogs(ctx context.Context) {
	if a.cfg.Groups == nil || a.cfg.Convs == nil {
		return
	}
	cv, ok := a.cfg.Convs.(interface {
		Compare(context.Context, convlog.Conv, [32]byte) error
	})
	if !ok {
		return
	}
	l := a.cfg.Convs.Log()
	for group, issuer := range a.dueComparisons(a.cfg.Clock.Now()) {
		c := convlog.Group(group)
		if !l.Participant(c, l.Self()) || l.Closed(c) {
			continue
		}
		var with, others [][32]byte
		for _, m := range l.Members(c) {
			switch {
			case m.Peer == l.Self():
			case m.Pub == issuer:
				with = append(with, m.Pub)
			default:
				others = append(others, m.Pub)
			}
		}
		if len(others) > 0 {
			with = append(with, others[mrand.IntN(len(others))])
		}
		for _, pub := range with {
			ctx, cancel := context.WithTimeout(ctx, publishTimeout)
			_ = cv.Compare(ctx, c, pub)
			cancel()
		}
	}
}

func (a *App) startJoinCompare() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	a.jc.mu.Lock()
	a.jc.stop, a.jc.done = cancel, done
	a.jc.mu.Unlock()
	go func() {
		defer close(done)
		t := time.NewTicker(joinCompareTick)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				a.CompareJoinedLogs(ctx)
			}
		}
	}()
}

func (a *App) stopJoinCompare() {
	a.jc.mu.Lock()
	stop, done := a.jc.stop, a.jc.done
	a.jc.stop, a.jc.done = nil, nil
	a.jc.mu.Unlock()
	if stop == nil {
		return
	}
	stop()
	<-done
}
