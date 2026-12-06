package mux

import "time"

// relayCallDead says whether the relay path of a call is dead, from the PINGs sent on it that have
// no PONG yet, when anything last came on it, and the PONG deadline.
func relayCallDead(sent []time.Time, last, now time.Time, deadline time.Duration) bool {
	for _, t := range sent {
		if now.Sub(t) > deadline {
			return true
		}
	}
	return false
}
