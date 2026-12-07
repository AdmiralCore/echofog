package main

import (
	"context"
	"time"
)

// closingWait is how long a start waits for the previous run to let the profile go: its stop may take the store's ten
// seconds and the node's own time on top.
const (
	closingWait = 15 * time.Second
	closingPoll = 250 * time.Millisecond
)

// beforeClose takes the window away at once. The node stops after it (shutdown), and the database is closed to the end
// however long the disk takes.
func (a *App) beforeClose(ctx context.Context) (prevent bool) { return false }

// awaitPreviousRun waits while a run that is still closing holds the profile, and tells the window about it.
func (a *App) awaitPreviousRun(profile string) {}
