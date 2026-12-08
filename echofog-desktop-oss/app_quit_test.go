package main

import (
	"context"
	"net"
	"os"
	"strings"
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

// ownProfile points everything the app keeps for a user at a folder of the test.
func ownProfile(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	for _, name := range []string{"USERPROFILE", "HOME", "APPDATA", "LOCALAPPDATA", "XDG_CACHE_HOME"} {
		t.Setenv(name, home)
	}
}

// A link clicked while the app closes must not bring the hidden window back: the new process starts instead.
func TestAClosingAppTakesNoMoreLinks(t *testing.T) {
	ownProfile(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a := &App{hideWindow: func(context.Context) {}}
	a.serveLinkHandoff(ctx)
	data, err := os.ReadFile(linkHandoffFile())
	if err != nil {
		t.Fatal(err)
	}
	addr, _, _ := strings.Cut(string(data), " ")
	a.beforeClose(ctx)
	if _, err := os.Stat(linkHandoffFile()); !os.IsNotExist(err) {
		t.Errorf("the way to the closing window is still written down: %v", err)
	}
	if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
		conn.Close()
		t.Error("the closing window still listens for links")
	}
}

// The password opens the profile only after the previous run has let it go.
func TestLoginAsksForThePreviousRun(t *testing.T) {
	ownProfile(t)
	var asked atomic.Int32
	a := NewApp()
	a.profileHeld = func(string) bool { asked.Add(1); return false }
	a.ctx = context.Background()
	a.SelectProfile("p")
	_ = a.Login("pass123") // there is no such profile: what is before the opening is the point
	if asked.Load() == 0 {
		t.Error("the login did not ask whether the profile is held")
	}
}
