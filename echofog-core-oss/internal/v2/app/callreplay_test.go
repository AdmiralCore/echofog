package app

import (
	"errors"
	"testing"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
)

// A call whose cancel never comes does not ring for ever: it ends by itself as a missed one and cannot be
// answered any more (CALL-REPLAY-1).
func TestARingingCallEndsByItself(t *testing.T) {
	g := newRingRig(t)
	over := make(chan time.Time)
	var asked time.Duration
	started := make(chan struct{})
	g.r.cfg.RingAfter = func(d time.Duration) <-chan time.Time { asked = d; close(started); return over }
	g.r.Handle(friend, signal("call_a", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("no timer for the ringing call")
	}
	if asked <= 0 || asked > time.Minute {
		t.Fatalf("a call rings for %v, want at most a minute", asked)
	}
	over <- g.now
	for end := time.Now().Add(2 * time.Second); g.states() != "incoming,missed"; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("states %q, want incoming,missed", g.states())
		}
	}
	if _, err := g.r.Accept("call_a"); !errors.Is(err, ErrNoSuchCall) {
		t.Fatalf("an expired call was answered: %v", err)
	}
}

// One caller rings with one call at a time: a flood of invitations leaves missed calls, not a pile of ringing ones.
func TestOneRingingCallPerCaller(t *testing.T) {
	g := newRingRig(t)
	g.r.Handle(friend, signal("call_1", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	g.r.Handle(friend, signal("call_2", chatpb.CallKind_CALL_KIND_INVITE), g.now)
	if got := g.states(); got != "incoming,missed,incoming" {
		t.Fatalf("states %q", got)
	}
	if _, err := g.r.Accept("call_1"); !errors.Is(err, ErrNoSuchCall) {
		t.Fatalf("the replaced call was answered: %v", err)
	}
	if _, err := g.r.Accept("call_2"); err != nil {
		t.Fatalf("the newest call: %v", err)
	}
}
