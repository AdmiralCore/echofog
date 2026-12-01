package session_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/carrier/memcarrier"
	"github.com/echofog/echofog-core/internal/v2/frame"
	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/mux"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// AcceptCarrier says which session a PATH_BIND went to, so that the node can keep what came with
// the carrier (the PEER_ADDR of a circuit that adds a path, services.md §6.4).
func TestAcceptCarrierTellsTheBoundSession(t *testing.T) {
	now := time.Now()
	a, b := newTestNode(t), newTestNode(t)
	ac, bc := a.cards(t, now), b.cards(t, now)
	aLocal := a.local(ac.peer, ac.own, []uint16{handshake.SuiteXK, handshake.SuiteXX}, false)
	bLocal := b.local(bc.peer, bc.own, []uint16{handshake.SuiteXK, handshake.SuiteXX}, false)
	aLocal.Features = []uint32{uint32(frame.FeaturePathMigration)}
	bLocal.Features = aLocal.Features
	est, srv, binder := establishWithBinder(t, memcarrier.NewQUIC(), verifyCard(t, bc.peer, now),
		aLocal, bLocal, session.AcceptConfig{})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	pair := memcarrier.NewQUIC()
	bound := make(chan *mux.Session, 1)
	done := make(chan error, 1)
	go func() {
		_, err := session.AcceptCarrier(ctx, pair.Server, session.AcceptConfig{Local: bLocal, Binder: binder,
			Kind: mux.PathDirect, OnBound: func(s *mux.Session) { bound <- s }})
		done <- err
	}()
	if _, err := est.BindCarrier(ctx, pair.Client, mux.PathDirect); err != nil {
		t.Fatalf("bind: %v", err)
	}
	if err := <-done; !errors.Is(err, session.ErrPathBound) {
		t.Fatalf("accept: %v", err)
	}
	select {
	case s := <-bound:
		if s != srv.Session {
			t.Fatal("another session was named")
		}
	default:
		t.Fatal("nothing was told")
	}
}
