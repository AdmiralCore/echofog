package mobile

import (
	"context"
	"strings"
	"time"

	"github.com/echofog/echofog-core/internal/v2/bootstrap"
	"github.com/echofog/echofog-core/internal/v2/node"
)

// A stand-in for the desktop's entry list and connection keeper until their domain is shared with the
// binding (docs/design/android-client.md §2.3): one entry node, the last one joined, is kept and
// dialed again whenever there is no session with it. A phone's process ends at any time, and the
// mailbox, the contacts' way in and every delivery start at that node.

const entryKey = "entry"

// The pauses between dials that bring nothing double from the first to the longest. With a session
// the keeper waits for its end. A session that ends sooner than keeperStable after the keeper saw it
// did not last: the next dial waits for the pause, so that a node that drops every session is not
// dialed without end.
const (
	keeperLongest = 5 * time.Minute
	keeperStable  = 10 * time.Second
	redialTimeout = 30 * time.Second
)

// keeperFirst is the first pause. keeperWatch is how often the keeper looks when nothing woke it:
// a fallback for what no event tells, such as a session told to go away. A test sets them far off.
// keeperWatches is told when the keeper begins to wait for the end of a session (tests).
var (
	keeperFirst   = 2 * time.Second
	keeperWatch   = 15 * time.Second
	keeperWatches = func() {}
)

// keptEntry returns the kept entry and the device it names.
func (i *instance) keptEntry() (bootstrap.Entry, node.DeviceID, bool) {
	raw, err := i.store.Store(mobileNS).Get([]byte(entryKey))
	if err != nil { // none was kept yet
		return bootstrap.Entry{}, node.DeviceID{}, false
	}
	es, err := bootstrap.Parse(string(raw), i.rt.Clock().Now())
	if err != nil || len(es) != 1 {
		return bootstrap.Entry{}, node.DeviceID{}, false
	}
	dev, ok := entryDevice(es[0])
	return es[0], dev, ok
}

// entryDevice is the device an entry names; a bare address names none, and joins nothing.
func entryDevice(e bootstrap.Entry) (node.DeviceID, bool) {
	switch {
	case e.Kind == bootstrap.KindDevice:
		return node.DeviceID(e.Device), true
	case e.Kind == bootstrap.KindCard && e.Card != nil:
		return node.DeviceID(e.Card.DeviceID), true
	}
	return node.DeviceID{}, false
}

func (i *instance) keepEntry(line string) error {
	return i.store.Store(mobileNS).Put([]byte(entryKey), []byte(strings.TrimSpace(line)))
}

// sessionWith reports whether a live session with the device exists. Status is no answer: the
// runtime's table keeps an ended session until it sweeps or replaces it.
func (i *instance) sessionWith(dev node.DeviceID) bool {
	_, ok := i.rt.SessionEnd(dev)
	return ok
}

// redial dials the kept entry unless a session with it lives, and reports whether nothing is left to
// do. A runtime that is suspended refuses the dial itself.
func (i *instance) redial(ctx context.Context) bool {
	e, dev, ok := i.keptEntry()
	if !ok || i.sessionWith(dev) {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, redialTimeout)
	defer cancel()
	return bootstrap.New(i.rt, []bootstrap.Entry{e}, i.rt.Clock().Now).Run(ctx).Joined == 1
}

// wakeKeeper makes the keeper look again at once, with its shortest pause.
func (i *instance) wakeKeeper() {
	select {
	case i.keeperWake <- struct{}{}:
	default:
	}
}

// startKeeper runs the keeper until close. A suspended node is left alone (FetchOnce dials for
// itself).
func (i *instance) startKeeper() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	i.cancels = append(i.cancels, func() {
		cancel()
		<-done // the store closes next
	})
	go func() {
		defer close(done)
		i.keep(ctx)
	}()
}

// keep looks at the session with the entry node when its end, a wake or the fallback poll says to,
// and dials when there is none.
func (i *instance) keep(ctx context.Context) {
	pause := keeperFirst
	var watched <-chan struct{} // the end of the session being waited for
	var since time.Time         // when the keeper first saw that session
	// grow gives the pause to wait now and doubles the next one
	grow := func() time.Duration {
		now := pause
		pause = min(2*pause, keeperLongest)
		return now
	}
	// sleep waits for d or a wake; false ends the keeper
	sleep := func(d time.Duration, end <-chan struct{}) (ended, running bool) {
		t := time.NewTimer(d)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return false, false
		case <-i.keeperWake:
			pause = keeperFirst
		case <-end: // nil: no session to wait for
			return true, true
		case <-t.C:
		}
		return false, true
	}
	for ctx.Err() == nil {
		wait := keeperWatch
		var end <-chan struct{}
		var dev node.DeviceID
		if i.rt.Background() != node.BackgroundSuspended {
			if !i.redial(ctx) {
				wait = grow()
			} else if _, d, kept := i.keptEntry(); kept {
				ch, live := i.rt.SessionEnd(d)
				switch {
				case !live: // it joined and is gone already
					wait = grow()
				case ch != watched:
					watched, since = ch, time.Now()
					end, dev = ch, d
					keeperWatches()
				default:
					if time.Since(since) >= keeperStable {
						pause = keeperFirst
					}
					end, dev = ch, d
				}
			}
		}
		ended, running := sleep(wait, end)
		if !running {
			return
		}
		if !ended || i.sessionWith(dev) {
			continue // a wake, the poll, or another session took the ended one's place
		}
		if time.Since(since) >= keeperStable {
			pause = keeperFirst // a session that lasted: dial at once
		} else if _, running := sleep(grow(), nil); !running {
			return
		}
	}
}
