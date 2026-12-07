package node

import (
	"slices"
	"sync"
	"testing"
	"time"
)

// The limits of the calls back (architect, 2026-12-01): at most eight in a round, first to those
// letters wait for, then to those there were letters with in the last seven days, nobody else; one
// who does not answer waits longer each time, from thirty seconds to a quarter of an hour; and no
// contact is called more than once in thirty seconds.

type callStand struct {
	t   *testing.T
	r   *Runtime
	clk *fakeClock

	waiting map[[32]byte]bool
	talked  map[[32]byte]time.Time
	ready   func(try int) bool
	answer  func(d DeviceID) callOutcome

	mu    sync.Mutex
	calls []DeviceID
}

func newCallStand(t *testing.T) *callStand {
	clk := &fakeClock{now: time.Unix(1_800_000_000, 0)}
	return &callStand{t: t, r: &Runtime{carrierClock: clk}, clk: clk,
		waiting: map[[32]byte]bool{}, talked: map[[32]byte]time.Time{},
		ready:  func(int) bool { return true },
		answer: func(DeviceID) callOutcome { return callSilent }}
}

// lose remembers the session of contact n as lost now.
func (s *callStand) lose(n byte) {
	s.r.noteLost(DeviceID{n}, [32]byte{n})
	s.clk.now = s.clk.now.Add(time.Millisecond)
}

// round runs one round of calls and returns whom it called, by contact number.
func (s *callStand) round() []int {
	s.calls = nil
	start := s.clk.now
	try := -1
	s.r.callRound(
		func(d time.Duration) bool { s.clk.now = s.clk.now.Add(d); return true },
		func() bool { try++; return s.ready(try) },
		func() (map[[32]byte]bool, map[[32]byte]time.Time) { return s.waiting, s.talked },
		func(d DeviceID) callOutcome {
			s.mu.Lock()
			s.calls = append(s.calls, d)
			s.mu.Unlock()
			return s.answer(d)
		})
	s.clk.now = start // the stand moves the clock itself between rounds
	var out []int
	for _, d := range s.calls {
		out = append(out, int(d[0]))
	}
	slices.Sort(out)
	return out
}

func TestCallBackCallsEightTheOnesWithLettersFirst(t *testing.T) {
	t.Parallel()
	s := newCallStand(t)
	for n := byte(1); n <= 16; n++ {
		s.lose(n)
	}
	for _, n := range []byte{2, 9, 14} {
		s.waiting[[32]byte{n}] = true
	}
	for _, n := range []byte{1, 3, 4, 5, 6, 7, 8} {
		s.talked[[32]byte{n}] = s.clk.now.Add(-time.Duration(n) * time.Hour)
	}
	s.talked[[32]byte{10}] = s.clk.now.Add(-8 * 24 * time.Hour) // longer ago than seven days

	got := s.round()
	// the three with letters waiting, then five of those talked with, the latest lost first
	if want := []int{2, 4, 5, 6, 7, 8, 9, 14}; !slices.Equal(got, want) {
		t.Fatalf("called %v, want %v", got, want)
	}

	// more with letters waiting than a round calls: eight of them and nobody else
	s = newCallStand(t)
	for n := byte(1); n <= 16; n++ {
		s.lose(n)
		s.waiting[[32]byte{n}] = n <= 12
		s.talked[[32]byte{n}] = s.clk.now
	}
	if got, want := s.round(), []int{5, 6, 7, 8, 9, 10, 11, 12}; !slices.Equal(got, want) {
		t.Fatalf("called %v, want %v", got, want)
	}
}

func TestCallBackWaitsLongerForOneWhoDoesNotAnswer(t *testing.T) {
	t.Parallel()
	s := newCallStand(t)
	s.lose(1)
	s.waiting[[32]byte{1}] = true
	if got := s.round(); !slices.Equal(got, []int{1}) {
		t.Fatalf("the first round called %v, want once", got)
	}
	want := 30 * time.Second
	for silent := 1; silent <= 8; silent++ {
		start := s.clk.now
		s.clk.now = start.Add(want - 18*time.Second) // a round takes some 15 s
		if got := s.round(); len(got) != 0 {
			t.Fatalf("after %d unanswered calls: called again before %s", silent, want)
		}
		s.clk.now = start.Add(want + want/5 + time.Second)
		s.lose(1) // it is remembered still, or lost anew
		if got := s.round(); !slices.Equal(got, []int{1}) {
			t.Fatalf("after %d unanswered calls: not called after %s and its spread: %v", silent, want, got)
		}
		want = min(2*want, 15*time.Minute)
	}
	if want != 15*time.Minute {
		t.Fatalf("the pause stops at %s", want)
	}
}

func TestCallBackCallsAContactOnceInThirtySeconds(t *testing.T) {
	t.Parallel()
	s := newCallStand(t)
	s.answer = func(DeviceID) callOutcome { return callAnswered }
	s.lose(1)
	s.waiting[[32]byte{1}] = true
	if got := s.round(); !slices.Equal(got, []int{1}) {
		t.Fatalf("called %v", got)
	}
	s.clk.now = s.clk.now.Add(10 * time.Second) // the round ends some 25 s after the call
	s.lose(1)                                   // its session is lost again
	if got := s.round(); len(got) != 0 {
		t.Fatalf("called again within 30 s: %v", got)
	}
	s.clk.now = s.clk.now.Add(21 * time.Second)
	if got := s.round(); !slices.Equal(got, []int{1}) {
		t.Fatalf("not called after 31 s: %v", got)
	}
}

// Nothing was sent where there was no relay to send it through: it counts neither against the round
// nor against the contact. A contact there is a session with already costs nothing either.
func TestCallBackCountsOnlyWhatWasSent(t *testing.T) {
	t.Parallel()
	s := newCallStand(t)
	for n := byte(1); n <= 8; n++ {
		s.lose(n)
		s.waiting[[32]byte{n}] = true
	}
	s.ready = func(try int) bool { return try >= 2 }
	if got := s.round(); len(got) != 8 {
		t.Fatalf("with the relay there from the third try: %d calls, want 8", len(got))
	}

	s = newCallStand(t)
	for n := byte(1); n <= 8; n++ {
		s.lose(n)
		s.waiting[[32]byte{n}] = true
	}
	first := true
	var mu sync.Mutex
	seen := map[DeviceID]bool{}
	s.answer = func(d DeviceID) callOutcome {
		mu.Lock()
		defer mu.Unlock()
		if !seen[d] {
			seen[d] = true
			return callNotSent
		}
		first = false
		return callSilent
	}
	if got := s.round(); len(got) != 16 || first {
		t.Fatalf("calls that sent nothing are tried again in the round: %d calls", len(got))
	}

	s = newCallStand(t)
	for n := byte(1); n <= 20; n++ {
		s.lose(n)
		s.waiting[[32]byte{n}] = true
	}
	s.answer = func(d DeviceID) callOutcome {
		if d[0] > 14 {
			return callThere // a session with it is there already
		}
		return callSilent
	}
	silent := 0
	for _, n := range s.round() {
		if n <= 14 {
			silent++
		}
	}
	if silent != 8 {
		t.Fatalf("%d calls sent in the round, want 8: those already there cost nothing", silent)
	}
}
