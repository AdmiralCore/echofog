//go:build windows

package nativecap

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func probes(window, iconic, monitor bool) sourceProbes {
	return sourceProbes{
		windowAlive:  func(windows.HWND) bool { return window },
		minimized:    func(windows.HWND) bool { return iconic },
		monitorAlive: func(uintptr) bool { return monitor },
	}
}

func TestCheckSourceWindow(t *testing.T) {
	win := captureTarget{hwnd: 42}
	if m, err := checkSource(win, probes(true, false, true)); m || err != nil {
		t.Fatalf("a shown window: minimized=%v err=%v", m, err)
	}
	if m, err := checkSource(win, probes(true, true, true)); !m || err != nil {
		t.Fatalf("a minimized window is not an end: minimized=%v err=%v", m, err)
	}
	if _, err := checkSource(win, probes(false, false, true)); err != errWindowClosed {
		t.Fatalf("a closed window: err=%v", err)
	}
	// closed wins over minimized
	if m, err := checkSource(win, probes(false, true, true)); m || err != errWindowClosed {
		t.Fatalf("closed and iconic: minimized=%v err=%v", m, err)
	}
}

func TestCheckSourceMonitor(t *testing.T) {
	mon := captureTarget{monitor: 7}
	if m, err := checkSource(mon, probes(false, true, true)); m || err != nil {
		t.Fatalf("a monitor that is there: minimized=%v err=%v", m, err)
	}
	if _, err := checkSource(mon, probes(true, false, false)); err != errMonitorGone {
		t.Fatalf("an unplugged monitor: err=%v", err)
	}
}

func TestBorderlessGateKeepsOnlyAYes(t *testing.T) {
	now := time.Unix(1000, 0)
	asked := 0
	answer := false
	g := &borderlessGate{ask: func() bool { asked++; return answer }, now: func() time.Time { return now }}

	if g.allowed() || asked != 1 {
		t.Fatalf("first ask: asked=%d", asked)
	}
	now = now.Add(10 * time.Second)
	if g.allowed() || asked != 1 {
		t.Fatalf("a refusal is not asked again within %v: asked=%d", borderlessRetry, asked)
	}
	now = now.Add(borderlessRetry)
	answer = true
	if !g.allowed() || asked != 2 {
		t.Fatalf("after the wait it asks again and gets a yes: asked=%d", asked)
	}
	answer = false
	now = now.Add(time.Hour)
	if !g.allowed() || asked != 2 {
		t.Fatalf("a yes stays and is not asked again: asked=%d", asked)
	}
}
