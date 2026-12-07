package mobile

import (
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// presenceEvery is how often the app in front looks which contacts have a session up. The runtime tells no one
// when a session ends, so the phone looks.
const presenceEvery = 3 * time.Second

// presence is what the screens were last told of who is connected.
type presence struct{ online map[string]bool }

// changes takes who is connected now and gives the peer:state signals of those that moved. A contact that is
// not listed any more is forgotten without a signal.
func (p *presence) changes(now map[string]bool) []string {
	var moved []string
	for n, on := range now {
		if on != p.online[n] {
			moved = append(moved, n)
		}
	}
	slices.Sort(moved)
	p.online = now
	out := make([]string, 0, len(moved))
	for _, n := range moved {
		out = append(out, peerStateEvent(n, now[n]))
	}
	return out
}

// watchPresence tells the screens which contacts came up or went away while the app is in front. The returned
// function ends it and waits for it.
func (i *instance) watchPresence() (stop func()) {
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		var seen presence
		tick := time.NewTicker(presenceEvery)
		defer tick.Stop()
		for {
			select {
			case <-quit:
				return
			case <-tick.C:
			}
			if !i.inFront() {
				continue
			}
			list, err := i.app.Contacts()
			if err != nil {
				continue
			}
			now := make(map[string]bool, len(list))
			for _, c := range list {
				if id, err := types.PeerIDFromString(c.Node); err == nil {
					now[c.Node] = i.app.Connected(id)
				}
			}
			for _, j := range seen.changes(now) {
				i.ev.emit(j)
			}
		}
	}()
	return func() { close(quit); <-done }
}

func (i *instance) inFront() bool {
	i.stateMu.Lock()
	defer i.stateMu.Unlock()
	return i.wanted != node.BackgroundLimited && i.wanted != node.BackgroundStandby && i.wanted != node.BackgroundSuspended
}
