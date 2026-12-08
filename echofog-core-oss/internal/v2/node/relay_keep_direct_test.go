package node_test

import (
	"context"
	"crypto/rand"
	"net"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/service"
)

// silencedConn is one end of a pipe that can go silent: it stays up and nothing gets through.
type silencedConn struct {
	net.Conn
	silent *atomic.Bool
}

func (c silencedConn) Write(p []byte) (int, error) {
	if c.silent.Load() {
		return len(p), nil
	}
	return c.Conn.Write(p)
}

// addDirectPath gives the call a direct path of its own, whose silence the test controls.
func (w *relayedCall) addDirectPath(t *testing.T) (id uint64, silent *atomic.Bool) {
	t.Helper()
	silent = &atomic.Bool{}
	a, b := net.Pipe()
	var binding [32]byte
	if _, err := rand.Read(binding[:]); err != nil {
		t.Fatal(err)
	}
	ca := mux.NewConn(silencedConn{a, silent}, mux.ConnConfig{Client: true, ChannelBinding: binding})
	cb := mux.NewConn(silencedConn{b, silent}, mux.ConnConfig{ChannelBinding: binding})
	t.Cleanup(func() { _ = ca.Close(); _ = cb.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	accepted := make(chan error, 1)
	go func() { accepted <- node.AcceptPathForTest(ctx, w.callee.rt, mux.NewGuard(cb)) }()
	id, err := w.caller.rt.AddPath(ctx, w.callee.id.DeviceID, node.DialOpt{Carrier: ca, PathKind: mux.PathDirect})
	if err != nil {
		t.Fatalf("a direct path: %v", err)
	}
	if err := <-accepted; err != nil {
		t.Fatalf("the callee takes the direct path: %v", err)
	}
	return id, silent
}

// The direct path of a call has gone silent and the relay circuit dies as well. The circuit that
// replaces it is the only way left: it becomes the active path, so that streams and the signals of
// the call go on it too, not only the media (review 789, finding 1, HIGH).
func TestNewCircuitTakesOverFromAFailingDirectPath(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, nil, asBuilt, asBuilt)
	stop := make(chan struct{})
	defer close(stop)
	go w.talk(stop)
	waitFor(t, 10*time.Second, "media through the relay", func() bool { return w.count() > 20 })

	direct, silent := w.addDirectPath(t)
	waitFor(t, 10*time.Second, "the direct path is the active one", func() bool {
		_, active, ok := w.session.Paths()
		return ok && active == direct
	})
	silent.Store(true)
	// the media goes on it and finds it silent; it is not dead for a minute yet
	waitFor(t, 20*time.Second, "the direct path is failing", func() bool { return w.session.MediaKinds()[mux.PathDirect] == 0 })

	_ = w.calleeLine.Server.Close()
	waitFor(t, 10*time.Second, "the circuit is gone", func() bool { return len(w.session.PathsOfKind(mux.PathRelay)) == 0 })
	time.Sleep(2500 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, old, err := w.callee.rt.Session(ctx, w.relay.id.DeviceID, node.DialOpt{}); err == nil {
		_ = old.Close()
	}
	w.callee.joinPair(t, w.relay)

	waitFor(t, 20*time.Second, "a new circuit is the active path", func() bool {
		_, active, ok := w.session.Paths()
		return ok && slices.Contains(w.session.PathsOfKind(mux.PathRelay), active)
	})
	// and a stream opens at once: it is not sent into the silence
	sctx, scancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer scancel()
	_, st, err := w.caller.rt.Open(sctx, w.callee.id.DeviceID, service.Chat, node.DialOpt{})
	if err != nil {
		t.Fatalf("a stream after the new circuit: %v", err)
	}
	_ = st.Close()
}

// longestGap is the longest stretch without media between from and to.
func (w *relayedCall) longestGap(from, to time.Time) time.Duration {
	w.mu.Lock()
	defer w.mu.Unlock()
	last, longest := from, time.Duration(0)
	for _, at := range w.arrived {
		if at.Before(from) || at.After(to) {
			continue
		}
		longest, last = max(longest, at.Sub(last)), at
	}
	return max(longest, to.Sub(last))
}

// A call is on a direct path and the path dies without a word. The call goes on over the relay
// within two seconds, in the same session (DIR-4).
func TestCallFallsBackToTheRelayWhenTheDirectPathDies(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, nil, asBuilt, asBuilt)
	stop := make(chan struct{})
	defer close(stop)
	go w.talk(stop)
	waitFor(t, 10*time.Second, "media through the relay", func() bool { return w.count() > 20 })
	direct, silent := w.addDirectPath(t)
	waitFor(t, 10*time.Second, "the media is on the direct path", func() bool {
		_, active, ok := w.session.Paths()
		return ok && active == direct
	})
	time.Sleep(3 * time.Second)

	died := time.Now()
	silent.Store(true)
	time.Sleep(8 * time.Second)
	gap := w.longestGap(died.Add(-500*time.Millisecond), time.Now())
	t.Logf("the longest gap in the media after the direct path died: %s", gap.Round(10*time.Millisecond))
	if gap > 2*time.Second {
		t.Errorf("the call was silent for %s, want at most 2s", gap.Round(10*time.Millisecond))
	}
	select {
	case <-w.session.Done():
		t.Fatal("the session of the call ended")
	default:
	}
}
