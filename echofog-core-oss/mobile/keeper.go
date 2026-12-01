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

// The pauses between dials that bring nothing double from the first to the longest; with a session
// the keeper only looks, every keeperWatch.
const (
	keeperFirst   = 2 * time.Second
	keeperLongest = 5 * time.Minute
	keeperWatch   = 15 * time.Second
	redialTimeout = 30 * time.Second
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
	e := es[0]
	switch {
	case e.Kind == bootstrap.KindDevice:
		return e, node.DeviceID(e.Device), true
	case e.Kind == bootstrap.KindCard && e.Card != nil:
		return e, node.DeviceID(e.Card.DeviceID), true
	}
	return bootstrap.Entry{}, node.DeviceID{}, false // a bare address joins nothing
}

func (i *instance) keepEntry(line string) error {
	return i.store.Store(mobileNS).Put([]byte(entryKey), []byte(strings.TrimSpace(line)))
}

// redial dials the kept entry unless a session with it lives, and reports whether nothing is left to
// do. A runtime that is suspended refuses the dial itself.
func (i *instance) redial(ctx context.Context) bool {
	e, dev, ok := i.keptEntry()
	if !ok {
		return true
	}
	for _, s := range i.rt.Status().Sessions {
		if s.Device == dev {
			return true
		}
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
		pause := keeperFirst
		for ctx.Err() == nil {
			wait := keeperWatch
			if i.rt.Background() != node.BackgroundSuspended {
				if i.redial(ctx) {
					pause = keeperFirst
				} else {
					wait, pause = pause, min(2*pause, keeperLongest)
				}
			}
			t := time.NewTimer(wait)
			select {
			case <-ctx.Done():
			case <-i.keeperWake:
				pause = keeperFirst
			case <-t.C:
			}
			t.Stop()
		}
	}()
}
