//go:build windows

package nativecap

import (
	"testing"
	"time"
)

// CAPTURE-FIX-2b: the counting in the stream loop, which the loop itself (it needs a GPU) cannot show.
func TestArrivedAddsEveryFrameOfTheEvent(t *testing.T) {
	s := &Stream{}
	clock := newFrameClock(30, time.Unix(0, 0))
	for _, got := range []int{3, 1, 0, 2} {
		s.arrived(got, clock)
	}
	if s.st.Captured != 6 {
		t.Fatalf("captured %d, want 3+1+0+2 = 6", s.st.Captured)
	}
	if s.arrived(0, clock) {
		t.Fatal("an event that brought no frame sends one")
	}
}

func TestArrivedSendsForAnOwedBeatOnly(t *testing.T) {
	s := &Stream{}
	t0 := time.Unix(0, 0)
	clock := newFrameClock(30, t0)
	if s.arrived(1, clock) {
		t.Fatal("a picture with no beat owed goes out at once")
	}
	clock.sent(t0)
	clock.owed = true
	if !s.arrived(2, clock) {
		t.Fatal("a picture for an owed beat does not go out")
	}
}

func TestBeatenCountsOnlyRepeatsOfAStillPicture(t *testing.T) {
	s := &Stream{}
	t0 := time.Unix(0, 0)
	clock := newFrameClock(30, t0)
	now := t0.Add(minFrameGap + time.Millisecond)
	if !s.beaten(now, clock) || s.st.Repeats != 1 {
		t.Fatalf("a still picture's repeat: repeats %d, want 1", s.st.Repeats)
	}
	clock.sent(now)
	clock.captured()
	now = now.Add(clock.interval)
	if !s.beaten(now, clock) || s.st.Repeats != 1 {
		t.Fatalf("a new picture is not a repeat: repeats %d, want 1", s.st.Repeats)
	}
	clock.sent(now)
	s.wantKey.Store(true)
	if !s.beaten(now.Add(clock.interval), clock) || s.st.Repeats != 1 {
		t.Fatalf("a keyframe asked for between beats is not a repeat: repeats %d", s.st.Repeats)
	}
}

// CAPTURE-FIX-3: the frames a picture event overwrites before they are encoded are counted as superseded
func TestSupersededCountsTheFramesOverwrittenBeforeTheyAreEncoded(t *testing.T) {
	s := &Stream{}
	s.superseded(1, false) // one new picture, nothing waiting: nothing superseded
	if s.st.Superseded != 0 {
		t.Fatalf("a lone picture superseded %d", s.st.Superseded)
	}
	s.superseded(3, false) // three frames in one event: two overwritten inside the event
	if s.st.Superseded != 2 {
		t.Fatalf("three frames in one event superseded %d, want 2", s.st.Superseded)
	}
	s.superseded(1, true) // a picture arrives while the previous one still waits for the encoder: that one is overwritten
	if s.st.Superseded != 3 {
		t.Fatalf("an unsent newest picture superseded: total %d, want 3", s.st.Superseded)
	}
}
