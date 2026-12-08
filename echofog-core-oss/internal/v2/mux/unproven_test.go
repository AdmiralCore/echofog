package mux

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// relayedPair is a session whose only path is a relay circuit, as between two clients without a
// listener.
func relayedPair(t *testing.T, mod func(a, b *Config)) (*pair, uint64) {
	t.Helper()
	pr := sessionPair(t, false, mod)
	id, _ := bindRelay(t, pr)
	if err := pr.a.AbandonPath(0, frame.CodeNoError); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return len(pathIDs(pr.a)) == 1 && len(pathIDs(pr.b)) == 1 })
	return pr, id
}

// bindLocal binds a path of the local network the way wire.md §8.6 does: unproven on both sides.
func bindLocal(t *testing.T, pr *pair) (uint64, *carrierEnds) {
	t.Helper()
	e := newCarrier(t, false)
	ctx := ctxT(t)
	type res struct {
		id  uint64
		err error
	}
	ch := make(chan res, 1)
	go func() {
		id, err := pr.a.BindPathUnproven(ctx, e.ga, PathDirect)
		ch <- res{id, err}
	}()
	s, err := pr.binder.AcceptPath(ctx, e.gb, PathDirect, BindOptions{Unproven: true,
		Allow: func(sid [16]byte) bool { return sid == pr.b.SID() }})
	if err != nil || s != pr.b {
		e.ca.Close()
		<-ch
		t.Fatalf("bind refused: %v", err)
	}
	r := <-ch
	if r.err != nil {
		t.Fatal(r.err)
	}
	return r.id, e
}

func provingTimers(a, b *Config) {
	tm := fastTimers()
	tm.PathDead, tm.FailSilence, tm.NoPathGrace = 20*time.Second, 10*time.Second, 20*time.Second
	tm.PongMin = 400 * time.Millisecond
	tm.ProveSpan, tm.ProveTimeout, tm.LocalProbe = 700*time.Millisecond, 5*time.Second, 300*time.Millisecond
	a.Timers, b.Timers = tm, tm
}

// A path of the local network is not used at once: media, the active path and the route see it only
// after it answered PINGs for a while.
func TestUnprovenPathIsNotUsedUntilItAnswered(t *testing.T) {
	pr, relayID := relayedPair(t, provingTimers)
	start := time.Now()
	id, _ := bindLocal(t, pr)
	for _, s := range []*Session{pr.a, pr.b} {
		if got := activeOf(s); got != relayID {
			t.Fatalf("active path %d right after the bind, want the relay path %d", got, relayID)
		}
		if k := s.MediaKinds(); k[PathDirect] != 0 || k[PathRelay] != 1 {
			t.Fatalf("media kinds %v right after the bind, want the relay path only", k)
		}
		if err := s.SendDatagramVia(PathDirect, frame.DgramCallAudio, []byte("early")); !errors.Is(err, ErrNoPathKind) {
			t.Fatalf("a datagram on an unproven path: %v", err)
		}
	}
	for _, s := range []*Session{pr.a, pr.b} {
		waitFor(t, func() bool { return activeOf(s) == id && s.MediaKinds()[PathDirect] == 1 })
	}
	if d := time.Since(start); d < 600*time.Millisecond {
		t.Fatalf("proven after %v: the PONGs have to be spread over a while", d)
	}
}

// A path asked for by name is taken only once it is proven, as any other.
func TestPreferPathTakesOnlyAProvenPath(t *testing.T) {
	pr, relayID := relayedPair(t, provingTimers)
	id, _ := bindLocal(t, pr)
	if pr.a.PreferPath(id) || activeOf(pr.a) != relayID {
		t.Fatalf("an unproven path was taken: active %d", activeOf(pr.a))
	}
	if pr.a.PreferPath(id+100) || activeOf(pr.a) != relayID {
		t.Fatalf("a path the session does not have was taken: active %d", activeOf(pr.a))
	}
	waitFor(t, func() bool { return activeOf(pr.a) == id })
	if !pr.a.PreferPath(id) || activeOf(pr.a) != id {
		t.Fatalf("a proven path was refused: active %d", activeOf(pr.a))
	}
}

// A path that never answers is not taken, and is abandoned.
func TestUnprovenPathThatStaysSilentIsAbandoned(t *testing.T) {
	pr, relayID := relayedPair(t, func(a, b *Config) {
		provingTimers(a, b)
		a.Timers.ProveTimeout, b.Timers.ProveTimeout = 900*time.Millisecond, 900*time.Millisecond
	})
	_, e := bindLocal(t, pr)
	e.ta.frozen.Store(true)
	e.tb.frozen.Store(true)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if activeOf(pr.a) != relayID || pr.a.MediaKinds()[PathDirect] != 0 {
			t.Fatalf("a silent path was taken: active %d, media %v", activeOf(pr.a), pr.a.MediaKinds())
		}
		if len(pathIDs(pr.a)) == 1 && len(pathIDs(pr.b)) == 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("the silent path is still there: %v / %v", pathIDs(pr.a), pathIDs(pr.b))
}

// A proven local path that stops answering gives the media back to the relay path quickly, long
// before it is dead.
func TestFailingLocalPathGivesMediaBackToTheRelay(t *testing.T) {
	pr, relayID := relayedPair(t, provingTimers)
	id, e := bindLocal(t, pr)
	waitFor(t, func() bool { return activeOf(pr.a) == id && activeOf(pr.b) == id })

	// B goes silent on the local path; A keeps sending media on it.
	e.tb.frozen.Store(true)
	start := time.Now()
	waitFor(t, func() bool {
		_ = pr.a.SendDatagramVia(PathDirect, frame.DgramCallAudio, []byte("media"))
		k := pr.a.MediaKinds()
		return k[PathDirect] == 0 && k[PathRelay] == 1
	})
	// the probe of an ordinary path would wait FailSilence/2 = 5 s here
	if d := time.Since(start); d > 2500*time.Millisecond {
		t.Fatalf("the dead local path was found after %v", d)
	}
	if got := activeOf(pr.a); got != relayID {
		t.Fatalf("active path %d, want the relay path %d", got, relayID)
	}
}

// The standby limit never takes the only relay path, however old it is: it is the way back.
func TestStandbyLimitKeepsTheOnlyRelayPath(t *testing.T) {
	pr, relayID := relayedPair(t, nil)
	for range 4 {
		bindNewPath(t, pr, false)
	}
	time.Sleep(300 * time.Millisecond)
	for _, s := range []*Session{pr.a, pr.b} {
		if got := s.PathsOfKind(PathRelay); len(got) != 1 || got[0] != relayID {
			t.Fatalf("relay paths %v of %v, want [%d]", got, pathIDs(s), relayID)
		}
		if n := len(pathIDs(s)); n > 3 {
			t.Fatalf("%d paths are kept", n)
		}
	}
}

// A carrier accepted for a local path may only add a path: no handshake, and only for a session
// the caller allows.
func TestAcceptPathTakesNothingButAnAllowedBind(t *testing.T) {
	pr := sessionPair(t, false, nil)
	t.Run("a handshake", func(t *testing.T) {
		e := newCarrier(t, false)
		ctx := ctxT(t)
		go func() {
			if raw, err := e.ca.OpenStream(ctx); err == nil {
				_, _ = raw.Write(frame.AppendFrame(nil, frame.Frame{Type: frame.TypeHsHello, Payload: []byte{1, 0, 1, 0, 1, 0}}))
			}
		}()
		s, err := pr.binder.AcceptPath(ctx, e.gb, PathDirect, BindOptions{Unproven: true, Allow: func([16]byte) bool { return true }})
		if s != nil || !errors.Is(err, ErrBindRefused) {
			t.Fatalf("a handshake on a bind-only carrier: %v, %v", s, err)
		}
		closedSilently(t, e)
	})
	t.Run("a session that is not allowed", func(t *testing.T) {
		e := newCarrier(t, false)
		ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := pr.a.BindPathUnproven(ctx, e.ga, PathDirect)
			done <- err
		}()
		s, err := pr.binder.AcceptPath(ctx, e.gb, PathDirect, BindOptions{Unproven: true, Allow: func([16]byte) bool { return false }})
		if s != nil || !errors.Is(err, ErrBindRefused) {
			t.Fatalf("a bind of a session not allowed: %v, %v", s, err)
		}
		if err := <-done; err == nil {
			t.Fatal("the refused bind succeeded on the other side")
		}
		closedSilently(t, e)
		if len(pathIDs(pr.b)) != 1 {
			t.Fatalf("paths %v", pathIDs(pr.b))
		}
	})
}

func closedSilently(t *testing.T, e *carrierEnds) {
	t.Helper()
	select {
	case <-e.cb.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the carrier was not closed")
	}
}
