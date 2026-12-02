package session

import "time"

// A change of the network the platform reports ends pauses of the carrier pairs, within limits: a
// network that flaps must not turn into a burst of handshakes, which is a pattern of its own
// (wire.md §10, "pauses of a carrier pair").
const (
	// forgiveGap is the least time between two liftings; an event inside it waits for its end.
	forgiveGap = 30 * time.Second
	// forgiveMax liftings fit in forgiveSpan; an event beyond them leaves the pauses alone.
	forgiveMax  = 6
	forgiveSpan = 10 * time.Minute
	// forgiveQuiet after the last lifting, the next one forgets the ladder too.
	forgiveQuiet = 10 * time.Minute
)

// forgiveState is the part of a PathPolicy that Forgive keeps; mu of the policy guards it.
type forgiveState struct {
	epoch  uint64      // the network a dial begins on: every event that counts begins the next
	lifted uint64      // the epoch the last lifting began
	lifts  []time.Time // the liftings of the last forgiveSpan
	last   time.Time   // the last lifting
	waits  bool        // an event inside forgiveGap: it lifts when the gap is over
}

// Epoch names the network a dial that begins now goes out on, for PenalizeSince.
func (p *PathPolicy) Epoch() uint64 {
	p.catchUp()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.net.epoch
}

// Forgive is a change of the network: the platform reported another one, or the same one back. The
// caller says so only while there is a network. It gives every paused pair one attempt at once;
// when that fails, the ladder of H15 goes on from where it was. After ten minutes without a lifting
// it lifts the pauses completely. A pair with a failed dial since its last success has one attempt
// at a time from then until a dial succeeds. The carriers that are open stay counted.
//
// Liftings are at least thirty seconds apart: for an event that comes sooner, Forgive returns the
// time its lifting is due (it happens by itself from then on). With six of them in the last ten
// minutes an event changes nothing here.
func (p *PathPolicy) Forgive() (due time.Time) {
	// a lifting that waits and is due is done by this very report, which is one of a network
	p.mu.Lock()
	defer p.mu.Unlock()
	now := p.clock.Now()
	if !p.roomLocked(now) {
		p.net.waits = false
		return time.Time{}
	}
	p.net.epoch++
	if !p.net.last.IsZero() && now.Sub(p.net.last) < forgiveGap {
		p.net.waits = true
		return p.net.last.Add(forgiveGap)
	}
	p.liftLocked(now)
	return time.Time{}
}

// roomLocked says whether one more lifting fits in forgiveSpan.
func (p *PathPolicy) roomLocked(now time.Time) bool {
	kept := p.net.lifts[:0]
	for _, at := range p.net.lifts {
		if now.Sub(at) < forgiveSpan {
			kept = append(kept, at)
		}
	}
	p.net.lifts = kept
	return len(kept) < forgiveMax
}

// catchUp does the lifting an event inside the gap left waiting, once the gap is over and while
// there is a network: on a device that is offline it keeps waiting, and spends neither the window
// nor one of the liftings. The network is asked without the lock, and only when a lifting is due.
func (p *PathPolicy) catchUp() {
	p.mu.Lock()
	due := p.dueLocked()
	p.mu.Unlock()
	if !due || p.online != nil && !p.online() {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.dueLocked() {
		p.net.waits = false
		if now := p.clock.Now(); p.roomLocked(now) {
			p.liftLocked(now)
		}
	}
}

func (p *PathPolicy) dueLocked() bool {
	return p.net.waits && p.clock.Now().Sub(p.net.last) >= forgiveGap
}

func (p *PathPolicy) liftLocked(now time.Time) {
	quiet := p.net.last.IsZero() || now.Sub(p.net.last) >= forgiveQuiet
	p.net.last, p.net.lifted, p.net.waits = now, p.net.epoch, false
	p.net.lifts = append(p.net.lifts, now)
	for _, st := range p.pairs {
		if quiet {
			st.failures, st.until, st.pass = 0, time.Time{}, false
		} else {
			st.pass = true // one attempt through whatever pause there is
		}
		st.refunded, st.spent = false, false
		// the carrier limit lets two dials go at once, and two would take both after every lifting
		st.single = st.failed
	}
}

// PenalizeSince is Penalize for a dial or a path of the network epoch names. When an event came
// after it began, its failure says nothing about the pair on the network that is there now and the
// slot is only returned, without a step of the ladder. A dial that began after the last lifting had
// the attempt that lifting gave: the pair then waits for the gap to end.
func (p *PathPolicy) PenalizeSince(pair Pair, epoch uint64) {
	p.catchUp()
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.state(pair)
	st.release()
	if !p.overtakenLocked(st, epoch) {
		p.punish(st, false)
	}
}

// PenalizeReleasedSince is PenalizeReleased under the same rule, for a penalty that waited for the
// end of a dial run. counted says whether it took a step of the ladder; until is the end of the
// window then.
func (p *PathPolicy) PenalizeReleasedSince(pair Pair, afterDrop bool, epoch uint64) (until time.Time, counted bool) {
	p.catchUp()
	p.mu.Lock()
	defer p.mu.Unlock()
	st := p.state(pair)
	if p.overtakenLocked(st, epoch) {
		return time.Time{}, false
	}
	return p.punish(st, afterDrop), true
}

// overtakenLocked says whether an event came after the failed dial or path of epoch began, and
// closes the pair until the gap ends when that one had the attempt of the last lifting.
func (p *PathPolicy) overtakenLocked(st *pairState, epoch uint64) bool {
	if epoch == p.net.epoch {
		return false
	}
	st.failed, st.single = true, true
	if epoch >= p.net.lifted {
		if end := p.net.last.Add(forgiveGap); end.After(st.until) && end.After(p.clock.Now()) {
			st.until, st.pass = end, false
		}
	}
	return true
}
