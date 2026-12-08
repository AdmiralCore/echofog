package main

import (
	"context"
	"log/slog"
	"time"

	api "github.com/echofog/echofog-core/pkg/api/node"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// closingWait is how long a start waits for the previous run to let the profile go: its stop may take the store's ten
// seconds and the node's own time on top.
const (
	closingWait = 15 * time.Second
	closingPoll = 250 * time.Millisecond
)

// beforeClose takes the window away at once. The node stops after it (shutdown), and the database is closed to the end
// however long the disk takes.
func (a *App) beforeClose(ctx context.Context) (prevent bool) {
	hide := a.hideWindow
	if hide == nil {
		hide = runtime.WindowHide
	}
	// first, so that a link clicked now starts the app again and does not bring this window back
	if stop := a.stopLinks.Load(); stop != nil {
		(*stop)()
	}
	hide(ctx)
	slog.Info("app: window hidden, closing")
	return false
}

// awaitPreviousRun waits while a run that is still closing holds the profile, and tells the window about it.
func (a *App) awaitPreviousRun(profile string) {
	held, say := a.profileHeld, a.sayClosing
	if held == nil {
		held = api.ProfileHeld
	}
	if say == nil {
		say = func(on bool) { safeEventsEmit(a.ctx, "profile_closing", on) }
	}
	busy := held(profile)
	if !busy {
		return
	}
	began := time.Now()
	say(true)
	defer say(false)
	for busy && time.Since(began) < closingWait {
		time.Sleep(closingPoll)
		busy = held(profile)
	}
	// still busy: the start goes on and says what it cannot open
	slog.Info("app: waited for the previous run", "ms", time.Since(began).Milliseconds(), "still_held", busy)
}
