package app

import (
	"bytes"
	"context"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/convlog"
)

// When the changes of the own profile go out (docs/protocol/v2/member-profile.md §5). The others take at
// most one record in ten minutes, so changes are not written one by one.

const (
	// profileWindow gathers the changes that follow the first one, such as a name and then a picture,
	// into one record.
	profileWindow = 30 * time.Second
	// profileSlack is added to the ten minutes: the others measure them by the times written in the two
	// records, and the earlier one is stamped a little after its time was noted here.
	profileSlack = time.Second
)

// profileTimers are the waits of the own profile.
type profileTimers struct {
	mu      sync.Mutex
	stopped bool
	gen     int               // a timer armed before the last stop does nothing
	window  func()            // cancels the gathering that is open; nil: none is
	held    map[string]func() // cancels the wait for the tenth minute, by space
	write   sync.Mutex        // one record at a time: the ten minutes are checked and spent together
	ctx     context.Context   // of what the timers write; ended by a stop
	cancel  context.CancelFunc
	running sync.WaitGroup // timers that are writing now: a stop waits for them
}

// enter admits a timer that came due, unless it was armed before the last stop; the caller holds mu
// and calls running.Done when it has written.
func (t *profileTimers) enter(gen int) (context.Context, bool) {
	if gen != t.gen {
		return nil, false
	}
	if t.ctx == nil {
		t.ctx, t.cancel = context.WithCancel(context.Background())
	}
	t.running.Add(1)
	return t.ctx, true
}

func (a *App) profileAfter(d time.Duration, fn func()) (stop func()) {
	if a.cfg.ProfileAfter != nil {
		return a.cfg.ProfileAfter(d, fn)
	}
	t := time.AfterFunc(d, fn)
	return func() { t.Stop() }
}

// profileStale says whether the record of this account in the space differs from what it should say.
func (a *App) profileStale(l *convlog.Log, id string) bool {
	c := convlog.Group(id)
	if l.Closed(c) || !l.Participant(c, l.Self()) {
		return false
	}
	want, say := a.shownProfile(l, id)
	if !say {
		return false
	}
	p, ok := l.MemberProfile(c, l.Self())
	return !ok || p.Name != want.Name || !bytes.Equal(p.Avatar, want.Avatar) ||
		(p.Permit != nil) != a.AllowContactFromSpaces()
}

// profileChanged notes the spaces whose record is now out of date and opens the gathering, unless one
// is open: the value is read when it ends. The note is kept, so a change survives a restart.
func (a *App) profileChanged() {
	b, cv, err := a.groupEnv()
	if err != nil {
		return
	}
	any := false
	for _, id := range b.ids() {
		if a.profileStale(cv.Log(), id) {
			_ = a.cfg.Store.Put(dirtyKey(id), []byte{1})
			any = true
		}
	}
	if !any {
		return
	}
	t := &a.pt
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.window != nil || t.stopped {
		return
	}
	gen := t.gen
	t.window = a.profileAfter(profileWindow, func() { a.endProfileWindow(gen) })
}

func (a *App) gatheringProfile() bool {
	a.pt.mu.Lock()
	defer a.pt.mu.Unlock()
	return a.pt.window != nil
}

func (a *App) endProfileWindow(gen int) {
	t := &a.pt
	t.mu.Lock()
	ctx, ok := t.enter(gen)
	if !ok {
		t.mu.Unlock()
		return
	}
	t.window = nil
	t.mu.Unlock()
	defer t.running.Done()
	b, _, err := a.groupEnv()
	if err != nil {
		return
	}
	for _, id := range b.ids() {
		a.publishHeld(ctx, id)
	}
}

// publishHeld writes a change that waits for the space, if the record still differs.
func (a *App) publishHeld(ctx context.Context, id string) {
	if _, err := a.cfg.Store.Get(dirtyKey(id)); err != nil {
		return
	}
	_, cv, err := a.groupEnv()
	if err != nil {
		return
	}
	if !a.profileStale(cv.Log(), id) {
		_ = a.cfg.Store.Delete(dirtyKey(id))
		return
	}
	a.publishProfile(ctx, id)
}

// holdProfile arms the timer that writes the change of a space once its ten minutes are over.
func (a *App) holdProfile(id string, wait time.Duration) {
	t := &a.pt
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.stopped || t.held[id] != nil {
		return
	}
	if t.held == nil {
		t.held = map[string]func(){}
	}
	gen := t.gen
	t.held[id] = a.profileAfter(wait, func() {
		t.mu.Lock()
		ctx, ok := t.enter(gen)
		if !ok {
			t.mu.Unlock()
			return
		}
		delete(t.held, id)
		gathering := t.window != nil
		t.mu.Unlock()
		defer t.running.Done()
		if !gathering { // else the end of the gathering writes it
			a.publishHeld(ctx, id)
		}
	})
}

// stopProfileTimers cancels the waits; the noted changes stay for the next start (MaintainProfiles).
func (a *App) stopProfileTimers() {
	t := &a.pt
	defer t.running.Wait() // after the lock is released
	t.mu.Lock()
	defer t.mu.Unlock()
	t.stopped = true
	t.gen++
	if t.cancel != nil {
		t.cancel()
		t.ctx, t.cancel = nil, nil
	}
	if t.window != nil {
		t.window()
		t.window = nil
	}
	for _, stop := range t.held {
		stop()
	}
	t.held = nil
}

func (a *App) resumeProfileTimers() {
	a.pt.mu.Lock()
	a.pt.stopped = false
	a.pt.mu.Unlock()
}
