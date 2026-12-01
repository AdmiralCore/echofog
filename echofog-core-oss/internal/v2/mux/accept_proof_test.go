package mux

import (
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// The side that accepts a direct path beside a relay path has not seen anything come back on it: it
// sends no media there until the path answered PINGs of its own, however the other side bound it
// (wire.md §8.6).
func TestAcceptingSideSendsNoMediaOnADirectPathBeforeItsProof(t *testing.T) {
	pr, relayID := relayedPair(t, provingTimers)
	start := time.Now()
	id, _ := bindNewPath(t, pr, false) // the binder takes it as proven; b accepts it
	if got := activeOf(pr.b); got != relayID {
		t.Fatalf("active path %d right after the bind, want the relay path %d", got, relayID)
	}
	if k := pr.b.MediaKinds(); k[PathDirect] != 0 || k[PathRelay] != 1 {
		t.Fatalf("media kinds %v right after the bind, want the relay path only", k)
	}
	if err := pr.b.SendDatagramVia(PathDirect, frame.DgramCallAudio, []byte("early")); !errors.Is(err, ErrNoPathKind) {
		t.Fatalf("a datagram on a path that was not proven: %v", err)
	}
	waitFor(t, func() bool { return activeOf(pr.b) == id && pr.b.MediaKinds()[PathDirect] == 1 })
	if d := time.Since(start); d < 600*time.Millisecond {
		t.Fatalf("proven after %v: the PONGs have to be spread over a while", d)
	}
}

// A path that carries nothing back never gets the accepting side's media: it is dropped, and the
// session stays on the relay path.
func TestAcceptingSideDropsADirectPathThatCarriesNothingBack(t *testing.T) {
	pr, relayID := relayedPair(t, func(a, b *Config) {
		provingTimers(a, b)
		b.Timers.ProveTimeout = 900 * time.Millisecond
	})
	_, e := bindNewPath(t, pr, false)
	e.ta.frozen.Store(true)
	e.tb.frozen.Store(true)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if got := activeOf(pr.b); got != relayID || pr.b.MediaKinds()[PathDirect] != 0 {
			t.Fatalf("the accepting side took the path: active %d, media %v", got, pr.b.MediaKinds())
		}
		if len(pathIDs(pr.b)) == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the path is still there: %v", pathIDs(pr.b))
}

// With no relay path there is nothing else to send on: an accepted direct path is used at once, as a
// network change needs.
func TestAcceptedDirectPathWithoutARelayIsUsedAtOnce(t *testing.T) {
	pr := sessionPair(t, false, provingTimers)
	id, _ := bindNewPath(t, pr, false)
	if err := pr.b.SetActivePath(id); err != nil {
		t.Fatal(err)
	}
	if err := pr.b.SendDatagramVia(PathDirect, frame.DgramCallAudio, []byte("now")); err != nil {
		t.Fatal(err)
	}
	if k := pr.b.MediaKinds(); k[PathDirect] != 2 {
		t.Fatalf("media kinds %v, want both direct paths", k)
	}
}

// A node that keeps no standby path cannot keep the relay path beside a new one: it uses the accepted
// path at once, or it would drop it before it was proven.
func TestAcceptedDirectPathWithoutStandbySlotsIsUsedAtOnce(t *testing.T) {
	pr, _ := relayedPair(t, provingTimers)
	// set afterwards: such a node would have dropped the relay path while the pair was made
	pr.b.mu.Lock()
	pr.b.cfg.MaxStandby = 0
	pr.b.mu.Unlock()
	id, _ := bindNewPath(t, pr, false)
	if got := activeOf(pr.b); got != id {
		t.Fatalf("active path %d right after the bind, want the new one %d", got, id)
	}
	if err := pr.b.SendDatagramVia(PathDirect, frame.DgramCallAudio, []byte("now")); err != nil {
		t.Fatal(err)
	}
}
