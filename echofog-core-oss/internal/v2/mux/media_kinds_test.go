package mux

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// Which path is healthy is asked among the kinds the caller may use. With call_route direct or
// relay, a path of the other kind that works says nothing: a path of the allowed kind that is late
// is still all there is (review 789, finding 4).
func TestMediaKindsJudgesHealthAmongTheAllowedKinds(t *testing.T) {
	pr := sessionPair(t, false, func(a, b *Config) {
		tm := fastTimers()
		tm.PathDead, tm.NoPathGrace = 20*time.Second, 20*time.Second
		a.Timers, b.Timers = tm, tm
	})
	relayID, _ := bindRelay(t, pr)
	if err := pr.a.AbandonPath(0, frame.CodeNoError); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(pathIDs(pr.a)) == 1 && len(pathIDs(pr.b)) == 1 })
	direct, e := bindNewPath(t, pr, false)
	waitFor(t, func() bool { return activeOf(pr.a) == direct })
	e.tb.frozen.Store(true) // the direct path goes silent towards A
	waitFor(t, func() bool {
		_ = pr.a.SendDatagramVia(PathDirect, frame.DgramCallAudio, []byte("media"))
		return isFailing(pr.a, direct) && activeOf(pr.a) == relayID
	})

	if k := pr.a.MediaKinds(); k[PathDirect] != 0 || k[PathRelay] != 1 {
		t.Fatalf("any kind: %v, want the healthy relay path only", k)
	}
	if k := pr.a.MediaKinds(PathDirect, PathRelay); k[PathDirect] != 0 || k[PathRelay] != 1 {
		t.Fatalf("both allowed: %v", k)
	}
	if k := pr.a.MediaKinds(PathDirect); k[PathDirect] != 1 {
		t.Fatalf("direct only: %v, want the failing direct path, the only one allowed", k)
	}
	if k := pr.a.MediaKinds(PathRelay); k[PathRelay] != 1 || k[PathDirect] != 0 {
		t.Fatalf("relay only: %v", k)
	}
}

// A path that has not proven itself carries nothing, even when it is the only one left: streams and
// signals wait rather than go onto it (review 789, finding 6).
func TestUnprovenPathDoesNotTakeOverWhenTheRelayDies(t *testing.T) {
	pr, relayID := relayedPair(t, func(a, b *Config) {
		provingTimers(a, b)
		a.Timers.ProveSpan, b.Timers.ProveSpan = 1500*time.Millisecond, 1500*time.Millisecond
	})
	id, _ := bindLocal(t, pr)
	if err := pr.a.AbandonPath(relayID, frame.CodeNoError); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(pathIDs(pr.a)) == 1 })
	if _, active, ok := pr.a.Paths(); ok && active == id {
		t.Fatalf("the unproven path %d became the active one", id)
	}
	select {
	case <-pr.a.Done():
		t.Fatal("the session ended while a path waited for its proof")
	default:
	}
	waitFor(t, func() bool { _, active, ok := pr.a.Paths(); return ok && active == id }) // proven, it takes over
}
