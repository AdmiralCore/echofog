package session_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/echofog/echofog-core/internal/v2/handshake"
	"github.com/echofog/echofog-core/internal/v2/session"
)

func cycleLocal(t *testing.T) session.LocalIdentity {
	t.Helper()
	n := newTestNode(t)
	c := n.cards(t, time.Now())
	return n.local(c.peer, c.own, []uint16{handshake.SuiteXK}, false)
}

// Two dials run at once and each needs the peer of the other on its way. Neither may wait for good: one is refused.
func TestTwoDialsDoNotWaitForEachOther(t *testing.T) {
	tbl, local := newTable(t), cycleLocal(t)
	a, b := [32]byte{1}, [32]byte{2}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startedA, startedB := make(chan struct{}), make(chan struct{})
	never := func(context.Context, ...session.DialOption) (*session.Established, error) {
		return nil, errors.New("a third dial")
	}
	through := func(mine, other chan struct{}, hop [32]byte) session.OpenFunc {
		return func(ctx context.Context, _ ...session.DialOption) (*session.Established, error) {
			close(mine)
			<-other
			_, err := tbl.Get(ctx, local, hop, never)
			return nil, err
		}
	}
	errs := make(chan error, 2)
	go func() { _, err := tbl.Get(ctx, local, a, through(startedA, startedB, b)); errs <- err }()
	go func() { _, err := tbl.Get(ctx, local, b, through(startedB, startedA, a)); errs <- err }()
	for range 2 {
		select {
		case err := <-errs:
			if !errors.Is(err, session.ErrDialCycle) {
				t.Fatalf("%v, want the refusal of a dial that waits for itself", err)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the two dials wait for each other")
		}
	}
}

// A dial made inside another one waits for the dial of a third peer that does not wait for it.
func TestADialInsideADialWaitsForAnIndependentOne(t *testing.T) {
	tbl, local := newTable(t), cycleLocal(t)
	a, b := [32]byte{1}, [32]byte{2}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	slow := errors.New("the slow dial failed")
	started, release := make(chan struct{}), make(chan struct{})
	go func() {
		_, _ = tbl.Get(ctx, local, b, func(context.Context, ...session.DialOption) (*session.Established, error) {
			close(started)
			<-release
			return nil, slow
		})
	}()
	<-started
	time.AfterFunc(100*time.Millisecond, func() { close(release) })
	_, err := tbl.Get(ctx, local, a, func(ctx context.Context, _ ...session.DialOption) (*session.Established, error) {
		_, err := tbl.Get(ctx, local, b, func(context.Context, ...session.DialOption) (*session.Established, error) {
			return nil, errors.New("a second dial of the same peer")
		})
		return nil, err
	})
	if !errors.Is(err, slow) {
		t.Fatalf("%v, want the answer of the dial that was waited for", err)
	}
}
