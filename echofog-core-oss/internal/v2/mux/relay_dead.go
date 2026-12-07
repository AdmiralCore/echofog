package mux

import "time"

// relayCallRetry is how long the first probe of a call's relay path is waited for before a second
// one is sent beside it.
const relayCallRetry = 400 * time.Millisecond

// relayCallDead says whether the relay path of a call is dead, from the PINGs sent on it that have
// no PONG yet, when anything last came on it, and the PONG deadline. A relay that is only busy must
// not be given up (the price is a new circuit): it takes two PINGs in a row without an answer, the
// first past its deadline and the second past half of it, and anything that came since a PING was
// sent takes that PING out of the count.
func relayCallDead(sent []time.Time, last, now time.Time, deadline time.Duration) bool {
	late, waiting := 0, 0
	for _, t := range sent {
		if last.After(t) {
			continue
		}
		if age := now.Sub(t); age > deadline {
			late++
		} else if age > deadline/2 {
			waiting++
		}
	}
	return late >= 2 || late == 1 && waiting >= 1
}
