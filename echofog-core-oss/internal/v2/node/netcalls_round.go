package node

import (
	"math/rand/v2"
	"slices"
	"sync"
	"time"
)

// One round of calls back, and its limits: a call through a relay is a CONNECT there, load for the
// relay and something it sees, so a round sends few, to those a call is worth the most, and leaves
// alone one who does not answer.
const (
	// callBudget calls are sent in a round at most; a call goes through one relay only.
	callBudget = 8
	// callApart is the least time between two calls to one contact, and the first pause of one who
	// did not answer: it doubles with every further call without an answer, up to callApartMost,
	// each pause spread by up to a fifth more.
	callApart     = 30 * time.Second
	callApartMost = 15 * time.Minute
	// callTalked is how recent the letters with a contact have to be for it to be called when none
	// waits for it.
	callTalked = 7 * 24 * time.Hour
	// callStates bounds the contacts whose pause is remembered.
	callStates = 64
)

// callOutcome is what became of one call back.
type callOutcome uint8

const (
	callThere    callOutcome = iota // a session with the contact is there already: nothing was sent
	callAnswered                    // the call went out and was answered
	callSilent                      // the call went out, nobody answered
	callNotSent                     // there was no relay to send it through
)

// callState is what a call to a contact left behind.
type callState struct {
	next   time.Time // no call before this
	silent int       // calls without an answer in a row
}

// noteLost remembers that the session of a contact's device is lost, or may be about to be.
func (r *Runtime) noteLost(d DeviceID, account [32]byte) {
	now := r.carrierClock.Now()
	r.lost.mu.Lock()
	defer r.lost.mu.Unlock()
	if r.lost.seen == nil {
		r.lost.seen = map[DeviceID]lostPeer{}
	}
	if _, known := r.lost.seen[d]; !known && len(r.lost.seen) >= lostMax {
		var oldest DeviceID
		var oldestAt time.Time
		first := true
		for k, p := range r.lost.seen {
			if first || p.at.Before(oldestAt) {
				oldest, oldestAt, first = k, p.at, false
			}
		}
		delete(r.lost.seen, oldest)
	}
	r.lost.seen[d] = lostPeer{at: now, account: account}
}

// toCall are at most n contacts a try calls: those letters wait for first, then those there were
// letters with in the last seven days, the latest lost first within each; nobody else, who is left
// to the pauses of whoever writes. Those already called in this round and those whose pause is not
// over are passed by, the expired ones forgotten.
func (r *Runtime) toCall(waiting map[[32]byte]bool, talked map[[32]byte]time.Time, called map[DeviceID]bool, n int) []DeviceID {
	now := r.carrierClock.Now()
	r.lost.mu.Lock()
	defer r.lost.mu.Unlock()
	type candidate struct {
		d     DeviceID
		class int
		at    time.Time
	}
	var list []candidate
	for d, p := range r.lost.seen {
		if now.Sub(p.at) > lostKeep {
			delete(r.lost.seen, d)
			continue
		}
		if called[d] {
			continue
		}
		if st := r.lost.calls[d]; st != nil && now.Before(st.next) {
			continue
		}
		last, ok := talked[p.account]
		switch {
		case waiting[p.account]:
			list = append(list, candidate{d, 0, p.at})
		case ok && now.Sub(last) <= callTalked:
			list = append(list, candidate{d, 1, p.at})
		}
	}
	slices.SortFunc(list, func(a, b candidate) int {
		if a.class != b.class {
			return a.class - b.class
		}
		return b.at.Compare(a.at)
	})
	var out []DeviceID
	for _, c := range list[:min(len(list), max(n, 0))] {
		out = append(out, c.d)
	}
	return out
}

// noteCall keeps what became of a call.
func (r *Runtime) noteCall(d DeviceID, o callOutcome) {
	if o == callNotSent {
		return
	}
	now := r.carrierClock.Now()
	r.lost.mu.Lock()
	defer r.lost.mu.Unlock()
	if o != callSilent {
		delete(r.lost.seen, d)
	}
	if o == callThere {
		delete(r.lost.calls, d)
		return
	}
	if r.lost.calls == nil {
		r.lost.calls = map[DeviceID]*callState{}
	}
	st := r.lost.calls[d]
	if st == nil {
		r.makeRoomLocked(now)
		st = &callState{}
		r.lost.calls[d] = st
	}
	if o == callAnswered {
		st.silent, st.next = 0, now.Add(callApart)
		return
	}
	st.silent++
	st.next = now.Add(silentPause(st.silent))
}

// makeRoomLocked keeps the remembered pauses under callStates: the one that ends soonest goes.
func (r *Runtime) makeRoomLocked(now time.Time) {
	for len(r.lost.calls) >= callStates {
		var soonest DeviceID
		var at time.Time
		first := true
		for k, st := range r.lost.calls {
			if first || st.next.Before(at) {
				soonest, at, first = k, st.next, false
			}
		}
		delete(r.lost.calls, soonest)
	}
}

// silentPause is the pause after the n-th call in a row without an answer. The spread only adds: a
// pause is never shorter than callApart.
func silentPause(n int) time.Duration {
	d := callApart
	for i := 1; i < n && d < callApartMost; i++ {
		d *= 2
	}
	d = min(d, callApartMost)
	return d + time.Duration(rand.Int64N(int64(d)/5+1))
}

// callRound is one round: a few tries over some seconds, for the relay may take that long to be
// there again; a contact is called once in it. wait pauses (false ends the round), ready says
// whether there is a way to send a call, talk tells what the letters are, call makes one.
func (r *Runtime) callRound(wait func(time.Duration) bool, ready func() bool,
	talk func() (map[[32]byte]bool, map[[32]byte]time.Time), call func(DeviceID) callOutcome) {
	left := callBudget
	called := map[DeviceID]bool{}
	for i, pause := range callBackWaits {
		if pause > 0 && !wait(pause) {
			return
		}
		// the last try goes ahead: a node may reach a contact without any relay
		if !ready() && i < len(callBackWaits)-1 {
			continue
		}
		waiting, talked := talk()
		picks := r.toCall(waiting, talked, called, left)
		outcomes := make([]callOutcome, len(picks))
		var wg sync.WaitGroup
		for k, d := range picks {
			wg.Add(1)
			go func() {
				defer wg.Done()
				outcomes[k] = call(d)
			}()
		}
		wg.Wait()
		for k, d := range picks {
			r.noteCall(d, outcomes[k])
			switch outcomes[k] {
			case callThere:
				called[d] = true
			case callAnswered, callSilent:
				called[d] = true
				left--
			}
		}
		if left <= 0 {
			return
		}
	}
}
