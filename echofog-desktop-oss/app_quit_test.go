package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

// The window goes before the node has stopped: a stop holds the app's lock for as long as the disk takes.
func TestQuitHidesTheWindowWhileTheStopRuns(t *testing.T) {
	hidden := false
	a := &App{hideWindow: func(context.Context) { hidden = true }}
	a.mu.Lock() // a slow stop
	defer a.mu.Unlock()
	done := make(chan bool, 1)
	go func() { done <- a.beforeClose(context.Background()) }()
	select {
	case prevent := <-done:
		if prevent {
			t.Error("the close was refused")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("hiding waits for the stop")
	}
	if !hidden {
		t.Error("the window was not hidden")
	}
}

// A second start waits for the first to let the profile go, says so, and goes on.
func TestStartWaitsForThePreviousRun(t *testing.T) {
	var asked atomic.Int32
	var said []bool
	a := &App{
		profileHeld: func(string) bool { return asked.Add(1) < 4 },
		sayClosing:  func(on bool) { said = append(said, on) },
	}
	a.awaitPreviousRun("p")
	if asked.Load() != 4 {
		t.Errorf("asked %d times, the profile is free at the fourth", asked.Load())
	}
	if len(said) != 2 || !said[0] || said[1] {
		t.Errorf("the window was told %v, want shown and then taken away", said)
	}
}

// Nothing is said when nobody holds the profile.
func TestStartWithAFreeProfileSaysNothing(t *testing.T) {
	a := &App{
		profileHeld: func(string) bool { return false },
		sayClosing:  func(bool) { t.Error("the window was told about a previous run") },
	}
	a.awaitPreviousRun("p")
}
