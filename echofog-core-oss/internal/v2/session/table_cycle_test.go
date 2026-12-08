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

// A caller of its own joins a dial that is made inside another one and is refused a hop there, because that hop waits for it. The
// refusal is not the caller's: it dials once more itself. The dial may answer with the refusal or with its own error.
func TestACallerOfItsOwnIsNotRefusedForTheCycleOfAnother(t *testing.T) {
	for _, swallow := range []bool{false, true} {
		tbl, local := newTable(t), cycleLocal(t)
		a, x := [32]byte{1}, [32]byte{2}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		inside, release := make(chan struct{}), make(chan struct{})
		direct, own := errors.New("no direct way"), errors.New("the caller's own dial")
		outer := make(chan struct{})
		go func() {
			defer close(outer)
			_, _ = tbl.Get(ctx, local, a, func(ctx context.Context, _ ...session.DialOption) (*session.Established, error) {
				_, err := tbl.Get(ctx, local, x, func(ctx context.Context, _ ...session.DialOption) (*session.Established, error) {
					close(inside)
					<-release
					_, err := tbl.Get(ctx, local, a, secondDial)
					if !errors.Is(err, session.ErrDialCycle) {
						t.Errorf("the hop: %v", err)
					}
					if swallow {
						return nil, direct
					}
					return nil, err
				})
				return nil, err
			})
		}()
		<-inside
		got := make(chan error, 1)
		go func() {
			_, err := tbl.Get(ctx, local, x, func(context.Context, ...session.DialOption) (*session.Established, error) { return nil, own })
			got <- err
		}()
		time.Sleep(100 * time.Millisecond) // the caller has joined
		close(release)
		if err := <-got; !errors.Is(err, own) {
			t.Errorf("swallow=%v: %v, want the answer of the caller's own dial", swallow, err)
		}
		<-outer
		cancel()
	}
}

func secondDial(context.Context, ...session.DialOption) (*session.Established, error) {
	return nil, errors.New("a second dial of a peer being dialed")
}

// A flight that was refused nothing answers every caller that waited for it: its failure is not dialed again.
func TestACallerOfItsOwnTakesTheFailureOfAWholeDial(t *testing.T) {
	tbl, local := newTable(t), cycleLocal(t)
	x := [32]byte{1}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	inside, release := make(chan struct{}), make(chan struct{})
	failed := errors.New("no way to the peer")
	first := make(chan struct{})
	go func() {
		defer close(first)
		_, _ = tbl.Get(ctx, local, x, func(context.Context, ...session.DialOption) (*session.Established, error) {
			close(inside)
			<-release
			return nil, failed
		})
	}()
	<-inside
	got := make(chan error, 1)
	go func() {
		_, err := tbl.Get(ctx, local, x, secondDial)
		got <- err
	}()
	time.Sleep(100 * time.Millisecond) // the caller has joined
	close(release)
	if err := <-got; !errors.Is(err, failed) {
		t.Fatalf("%v, want the failure of the dial that was waited for", err)
	}
	<-first
}
