package node

import "time"

// callOutcome is what became of one call back.
type callOutcome uint8

const (
	callThere    callOutcome = iota // a session with the contact is there already: nothing was sent
	callAnswered                    // the call went out and was answered
	callSilent                      // the call went out, nobody answered
	callNotSent                     // there was no relay to send it through
)

func (r *Runtime) noteLost(d DeviceID, account [32]byte) {}

func (r *Runtime) callRound(wait func(time.Duration) bool, ready func() bool,
	talk func() (map[[32]byte]bool, map[[32]byte]time.Time), call func(DeviceID) callOutcome) {
}
