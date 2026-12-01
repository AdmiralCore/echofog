package node

import "time"

// What follows a change of the network the platform reported (NetworkChanged): the same network
// back after a while without one counts as a change. Nothing here touches a timer of a session.

// forgivePauses lifts pauses of the carrier pairs for the network that is there now, within the
// limits of the policy (session/forgive.go). A device without a single address has no network to
// lift them for: the report of the loss changes nothing here, so that it does not stand in the way
// of the report of the return. When the policy puts the lifting off, whoever waits is woken again
// at the time it is due.
func (r *Runtime) forgivePauses() {
	if !r.hasNetwork() {
		return
	}
	due := r.policy.Forgive()
	if due.IsZero() {
		return
	}
	r.netWakeMu.Lock()
	defer r.netWakeMu.Unlock()
	if r.netWake != nil {
		r.netWake.Stop()
	}
	r.netWake = r.carrierClock.AfterFunc(due.Sub(r.carrierClock.Now())+time.Millisecond, func() {
		if r.running() {
			r.wakeWaiting()
		}
	})
}

// hasNetwork says whether the device has a network at all, asked now: the platform's callback when
// the build has one (mobile), otherwise the interfaces, without those software makes
// (netadapters.go).
func (r *Runtime) hasNetwork() bool {
	if f := r.cfg.Profile.LocalAddrs; f != nil {
		return len(f()) > 0
	}
	return networkAmong(systemAdapters())
}

// afterNetworkChange runs once the sessions that could move have moved. A session left without a
// path is not what the node is connected by: it ends now, not when its grace is over, so that
// whoever needs the peer, or counts the sessions, dials at once. Then whoever waits is woken.
func (r *Runtime) afterNetworkChange() {
	if table := r.table; table != nil {
		for _, est := range table.Sessions() {
			if est == nil || est.Session == nil {
				continue
			}
			if _, _, ok := est.Paths(); ok {
				continue
			}
			if table.Discard(est, "network changed") {
				_ = est.Session.Close() // without a path there is no GOAWAY to wait for
			}
		}
	}
	r.wakeWaiting()
}

// wakeWaiting ends the pauses of what waits for the network: the relays are asked to hold the
// rendezvous IDs again, what waits to be sent is due and the mailbox is asked now.
func (r *Runtime) wakeWaiting() {
	if r.relayc != nil {
		r.relayc.kickRegister()
	}
	r.RetryChat(nil)
	r.WakeMailbox()
}
