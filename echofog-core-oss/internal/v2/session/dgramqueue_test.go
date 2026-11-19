package session_test

import (
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// The receive datagram queue ceiling configured for a session reaches the mux on both sides of a
// handshake; unset keeps the mux default (STREAM-FIX-6).
func TestDatagramQueueBytesReachesTheMux(t *testing.T) {
	now := time.Now()
	a, b := newTestNode(t), newTestNode(t)
	ac, bc := a.cards(t, now), b.cards(t, now)
	aL := a.local(ac.peer, ac.own, []uint16{handshake.SuiteXK, handshake.SuiteXX}, false)
	bL := b.local(bc.peer, bc.own, []uint16{handshake.SuiteXK, handshake.SuiteXX}, false)

	est, srv := establishWith(t, memcarrier.NewQUIC(), verifyCard(t, bc.peer, now), aL,
		session.AcceptConfig{Local: bL, DatagramQueueBytes: 1 << 20}, session.WithDatagramQueueBytes(2<<20))
	if got := srv.Session.DatagramQueueBytes(); got != 1<<20 {
		t.Fatalf("accepting side ceiling = %d, want %d", got, 1<<20)
	}
	if got := est.Session.DatagramQueueBytes(); got != 2<<20 {
		t.Fatalf("dialing side ceiling = %d, want %d", got, 2<<20)
	}

	est, srv = establishWith(t, memcarrier.NewQUIC(), verifyCard(t, bc.peer, now), aL, session.AcceptConfig{Local: bL})
	if got := srv.Session.DatagramQueueBytes(); got != mux.DefaultDatagramQueueBytes {
		t.Fatalf("default accepting ceiling = %d, want %d", got, mux.DefaultDatagramQueueBytes)
	}
	if got := est.Session.DatagramQueueBytes(); got != mux.DefaultDatagramQueueBytes {
		t.Fatalf("default dialing ceiling = %d, want %d", got, mux.DefaultDatagramQueueBytes)
	}
}
