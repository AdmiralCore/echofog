package convsync

import (
	"testing"
	"time"
)

// A member left alone for silence is asked again after the network was away: the silence was ours.
// The pauses are drawn apart.
func TestSilencePausesStartOverAfterAReturnAndAreDrawnApart(t *testing.T) {
	e := &Engine{rounds: newRoundState()}
	p := e.peerLocked(peerKey{})
	p.silent, p.asked, p.wait = 3, time.Unix(1_700_000_000, 0), 6*time.Hour
	e.NetworkReturned()
	if p.silent != 0 || p.wait != 0 {
		t.Fatalf("still silent %d, waiting %v", p.silent, p.wait)
	}
	if got := e.waitFor(2); got != time.Hour {
		t.Fatalf("without a jitter the pause is the table's: %v", got)
	}
	e.jitter = func(d time.Duration) time.Duration { return d / 2 }
	if got := e.waitFor(2); got != 30*time.Minute {
		t.Fatalf("the pause is not drawn: %v", got)
	}
}
