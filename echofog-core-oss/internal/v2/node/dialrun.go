package node

import (
	"context"
	"fmt"
	"slices"
	"sync"

	"github.com/echofog/echofog-core/internal/v2/carrier"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// A dial run is one pass of a caller over its candidates: the connection keeper's pass over the
// known cards, the entry lines and the cards of the entry nodes. Several candidates may name one
// carrier pair (the H15 key is host and SNI, no port), so within a run
//
//   - the penalty of a pair waits for the end of the run: the first failure (a stale entry line)
//     must not close the pair before the next candidate (the node's card) is tried;
//   - a pair gets at most runPairAttempts failed handshakes, those in flight included;
//   - the pair is then penalized once. A handshake that worked after the failures clears the debt.
const runPairAttempts = 2

type dialRunKey struct{}

type dialRun struct {
	r *Runtime

	mu    sync.Mutex
	ended bool
	pairs map[session.Pair]*runPair
}

type runPair struct {
	pending, failed int
	owed            bool   // a failure whose penalty waits for the end of the run
	epoch           uint64 // the network the latest of those failures was on
}

// BeginDialRun starts one dial run. Dials under the returned context belong to it; the returned
// function ends the run and applies the penalties it owes. A dial that outlives the run is an
// ordinary one.
func (r *Runtime) BeginDialRun(ctx context.Context) (context.Context, func()) {
	d := &dialRun{r: r, pairs: map[session.Pair]*runPair{}}
	return context.WithValue(ctx, dialRunKey{}, d), d.end
}

// dialRunOf is the run a dial belongs to, or nil. Every method of a nil run does nothing.
func (r *Runtime) dialRunOf(ctx context.Context) *dialRun {
	d, _ := ctx.Value(dialRunKey{}).(*dialRun)
	if d == nil || d.r != r {
		return nil
	}
	return d
}

func (d *dialRun) pair(p session.Pair) *runPair {
	st := d.pairs[p]
	if st == nil {
		st = &runPair{}
		d.pairs[p] = st
	}
	return st
}

// admit drops the attempts to the pairs that have spent their share of the run and marks the
// other pairs, returned in taken, as being tried; settle must follow. A plan with nothing but
// spent pairs is refused.
func (d *dialRun) admit(attempts []carrier.Attempt) (out []carrier.Attempt, taken []session.Pair, err error) {
	if d == nil {
		return attempts, nil, nil
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ended {
		return attempts, nil, nil
	}
	var spent *session.Pair
	direct := 0
	for _, a := range attempts {
		if a.Kind != carrier.AttemptCarrier || a.Addr == nil {
			out = append(out, a)
			continue
		}
		p := pairOfAttempt(a)
		if !slices.Contains(taken, p) {
			st := d.pair(p)
			if st.pending+st.failed >= runPairAttempts {
				spent = &p
				continue
			}
			st.pending++
			taken = append(taken, p)
		}
		direct++
		out = append(out, a)
	}
	if direct == 0 && spent != nil {
		return nil, nil, fmt.Errorf("node: no carrier attempt left in this dial run: %w",
			&session.PathLimitError{Pair: *spent, Limit: runPairAttempts})
	}
	return out, taken, nil
}

// settle ends the tries admit started: a pair in failed spends one of its share.
func (d *dialRun) settle(taken, failed []session.Pair) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, p := range taken {
		st := d.pair(p)
		st.pending--
		if slices.Contains(failed, p) {
			st.failed++
		}
	}
}

// open says whether there is a run that has not ended.
func (d *dialRun) open() bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return !d.ended
}

// owe takes over the penalty of a pair; false: there is no run to wait for.
func (d *dialRun) owe(p session.Pair, epoch uint64) bool {
	if d == nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ended {
		return false
	}
	st := d.pair(p)
	st.owed, st.epoch = true, max(st.epoch, epoch)
	return true
}

// worked clears what a pair owes: it has just answered.
func (d *dialRun) worked(p session.Pair) {
	if d == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pair(p).owed = false
}

func (d *dialRun) end() {
	d.mu.Lock()
	owed := map[session.Pair]uint64{}
	if !d.ended {
		d.ended = true
		for p, st := range d.pairs {
			if st.owed {
				owed[p] = st.epoch
			}
		}
	}
	d.mu.Unlock()
	for p, epoch := range owed {
		// a change of the network since the failure lets the debt go (session/forgive.go)
		d.r.penalizeReleased(p, epoch)
	}
}
