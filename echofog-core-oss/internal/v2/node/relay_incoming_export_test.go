package node

import "time"

// SetIncomingTimes sets how long an incoming circuit waits for a place and how often the dropped
// ones are written, for nodes made after it; the returned function puts the old values back.
func SetIncomingTimes(wait, every time.Duration) func() {
	w, e := incomingWait, incomingDropsEvery
	incomingWait, incomingDropsEvery = wait, every
	return func() { incomingWait, incomingDropsEvery = w, e }
}

// SetIncomingDropsEvery sets how often the dropped circuits are written, for nodes made after it,
// and leaves the wait for a place as it is; the returned function puts the old value back.
func SetIncomingDropsEvery(every time.Duration) func() { return SetIncomingTimes(incomingWait, every) }

// IncomingPlaces is how many circuit handshakes the node answers at once.
func IncomingPlaces(r *Runtime) int { return cap(r.relayc.sem) }

// FillIncomingPlaces takes every handshake place for incoming circuits of the node; the returned
// function gives them back.
func FillIncomingPlaces(r *Runtime) func() {
	n := cap(r.relayc.sem)
	for range n {
		r.relayc.sem <- struct{}{}
	}
	return func() {
		for range n {
			<-r.relayc.sem
		}
	}
}
