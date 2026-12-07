package node_test

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/access"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/punch"
)

// breakCalleeLine cuts the callee's line to the relay, which ends the circuit, and brings the
// callee back to the relay as its link keeper would.
func (w *relayedCall) breakCalleeLine(t *testing.T) {
	t.Helper()
	_ = w.calleeLine.Server.Close()
	waitFor(t, 10*time.Second, "the circuit is gone", func() bool { return w.session.PathKinds()[mux.PathRelay] == 0 })
	time.Sleep(500 * time.Millisecond)
	if _, old, err := w.callee.rt.Session(t.Context(), w.relay.id.DeviceID, node.DialOpt{}); err == nil {
		_ = old.Close()
	}
	w.calleeLine = w.callee.joinPair(t, w.relay)
}

// A repair opens a way to a peer by itself, so it must not do so to a contact that was blocked or
// revoked since the session was made (CALL-RELAY-1b, acceptance F2).
func TestRelayRepairOpensNothingToABarredContact(t *testing.T) {
	t.Parallel()
	var barred atomic.Bool
	var callee node.NodeID
	w := newRelayedCall(t, nil, func(c *node.Config) {
		asBuilt(c)
		m, err := access.New(access.Config{KV: c.Store.Store(access.Namespace), Cards: c.Cards, NoListener: true,
			Barred: func(nd [32]byte) bool { return barred.Load() && node.NodeID(nd) == callee }})
		if err != nil {
			t.Fatalf("access: %v", err)
		}
		t.Cleanup(m.Close)
		c.Access = m
	}, asBuilt)
	callee = w.callee.id.NodeID
	stop := make(chan struct{})
	defer close(stop)
	go w.talk(stop)
	waitFor(t, 10*time.Second, "media through the relay", func() bool { return w.count() > 20 })

	barred.Store(true)
	w.breakCalleeLine(t)
	before := w.count()
	// well past the first tries of a repair
	time.Sleep(9 * time.Second)
	if n := w.count() - before; n != 0 || w.session.PathKinds()[mux.PathRelay] != 0 {
		t.Fatalf("%d media units reached the barred contact, paths %v", n, w.session.PathKinds())
	}
}

// Until the callee gives the caller a secret of its own, a new circuit is asked for by the secret of
// the link, which everybody the link reached holds. It must be asked with CONNECT.expect, as the
// first one was: without it another holder who registered the same ID takes the call away
// (CALL-RELAY-1b, acceptance F2; drafts/reach-card.md §6, W3).
func TestNewCircuitBySharedSecretStillNamesItsPeer(t *testing.T) {
	t.Parallel()
	w := newRelayedCall(t, nil, asBuilt, asBuilt)
	stop := make(chan struct{})
	defer close(stop)
	go w.talk(stop)
	waitFor(t, 10*time.Second, "media through the relay", func() bool { return w.count() > 20 })

	squatter := newReachClient(t)
	squatter.join(t, w.relay)
	registerAs(t, squatter, w.relay, punch.RendezvousID(w.linkSecret, punch.Day(time.Now())))
	// the caller holds no secret of the callee's own: only the link's, kept from the first dial
	if err := w.caller.rt.ForgetReachEntryForTest(w.callee.id.NodeID); err != nil {
		t.Fatalf("forget the reach entry: %v", err)
	}

	w.breakCalleeLine(t)
	before := w.count()
	waitFor(t, 20*time.Second, "media again, from the callee and not from another holder of the link",
		func() bool { return w.count() > before+20 })
}
