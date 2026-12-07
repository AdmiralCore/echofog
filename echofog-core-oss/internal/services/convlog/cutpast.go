package convlog

import "github.com/echofog/echofog-core/pkg/api/types"

// What a cut asks of its target's chains: whether an event is in the causal past of what the actor
// saw, and whether a chain passes through an admission. A member who leaves and comes back many times
// has one cut each time over much the same history, so the events are indexed once and a past is only
// the places it ends at.

// chains are the events of one member as their prev hashes join them, cut into runs: along a run
// each event names the one before it.
type chains struct {
	at   map[chainHash]place
	runs []run
}

// place is the i-th event of a run; no event has run -1.
type place struct{ run, i int }

type run struct {
	from place // what the run's first event names; nowhere when that is nothing held
	root chainHash
	// open: the event root is not held, so what lies behind it is not known
	open bool
	n    int
}

var nowhere = place{run: -1}

func newChains() *chains { return &chains{at: map[chainHash]place{}} }

// add indexes h and everything reached from it by following prev through the target's events, and
// returns the place of h. A hash whose event is not held is indexed too.
func (x *chains) add(m *members, target types.PeerID, h chainHash) place {
	var path []chainHash // newest first
	from, open := nowhere, false
	for h != (chainHash{}) {
		if p, ok := x.at[h]; ok {
			from = p
			break
		}
		x.at[h] = nowhere // placed below; meeting it again here would be a cycle
		path = append(path, h)
		prev, ok := m.prevOf(target, h)
		if !ok {
			open = true
			break
		}
		h = prev
	}
	for i := len(path) - 1; i >= 0; i-- {
		if from.run >= 0 && from.i == x.runs[from.run].n-1 {
			x.runs[from.run].n++
			from.i++
		} else {
			x.runs = append(x.runs, run{from: from, root: path[i], open: open && i == len(path)-1, n: 1})
			from = place{run: len(x.runs) - 1}
		}
		x.at[path[i]] = from
	}
	return from
}

// chainSet is a set of events of one member.
type chainSet interface{ has(chainHash) bool }

// pastSet is a causal past: of each run it takes, the events up to a place.
type pastSet struct {
	x    *chains
	upto map[int]int
}

func (p pastSet) has(h chainHash) bool {
	at, ok := p.x.at[h]
	if !ok {
		return false
	}
	n, ok := p.upto[at.run]
	return ok && at.i <= n
}

// pastOf is the causal past of seen: every hash reached from it by following prev through the
// target's events. A hash whose event is not held belongs to it; what lies behind it is not known.
// x is shared by the pasts of the target that are made together.
func (m *members) pastOf(x *chains, target types.PeerID, seen []chainHash) chainSet {
	if m.ref != nil {
		return m.ref.past(m, target, seen)
	}
	p := pastSet{x: x, upto: map[int]int{}}
	for _, h := range seen {
		if h == (chainHash{}) {
			continue
		}
		for at := x.add(m, target, h); at.run >= 0; at = x.runs[at.run].from {
			n, taken := p.upto[at.run]
			if !taken || at.i > n {
				p.upto[at.run] = at.i
			}
			if taken {
				break // what the run hangs from is in already
			}
		}
	}
	return p
}

// reaches reports whether the chain of target that goes back from h passes through join.
func (m *members) reaches(target types.PeerID, h, join chainHash) bool {
	if m.ref != nil {
		return m.ref.reaches(m, target, h, join)
	}
	if h == (chainHash{}) {
		return false
	}
	x := m.chains[target]
	if x == nil {
		x = newChains()
		if m.chains == nil {
			m.chains = map[types.PeerID]*chains{}
		}
		m.chains[target] = x
	}
	for {
		at := x.add(m, target, h)
		j, held := x.at[join]
		last := at.run
		for at.run >= 0 && (!held || at.run != j.run) {
			last = at.run
			at = x.runs[at.run].from
		}
		if at.run >= 0 {
			return j.i <= at.i
		}
		// the chain ends before it meets join: where it ends for a missing event, that one may have
		// been stored since it was indexed
		if !x.runs[last].open {
			return false
		}
		if _, ok := m.prevOf(target, x.runs[last].root); !ok {
			return false
		}
		x = newChains()
		m.chains[target] = x
	}
}

// chainRef answers what pastOf and reaches answer in another way: the tests hold the answers of the
// index against it.
type chainRef interface {
	past(m *members, target types.PeerID, seen []chainHash) chainSet
	reaches(m *members, target types.PeerID, h, join chainHash) bool
}
