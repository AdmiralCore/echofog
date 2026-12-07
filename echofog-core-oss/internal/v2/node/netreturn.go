package node

import (
	"time"

	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/session"
)

// What follows a change of the network the platform reported (NetworkChanged): the same network
// back after a while without one counts as a change. Nothing here touches a timer of a session.

// forgivePauses lifts pauses of the carrier pairs for the network that is there now, within the
// limits of the policy (session/forgive.go). A device without a single address has no network to
// lift them for: the report of the loss changes nothing here, so that it does not stand in the way
// of the report of the return. When the policy puts the lifting off, whoever waits is woken again
// at the time it is due, and the contacts are called back then. lifted says the pauses were lifted
// now.
func (r *Runtime) forgivePauses() (lifted bool) {
	if !r.hasNetwork() {
		return false
	}
	before := r.policy.Epoch()
	due := r.policy.Forgive()
	if due.IsZero() {
		return r.policy.Epoch() != before // an event beyond the limit begins nothing
	}
	r.netWakeMu.Lock()
	defer r.netWakeMu.Unlock()
	if r.netWake != nil {
		r.netWake.Stop()
	}
	r.netWake = r.carrierClock.AfterFunc(due.Sub(r.carrierClock.Now())+time.Millisecond, func() {
		if r.running() && r.hasNetwork() { // without one the lifting waits, and so do the calls
			r.wakeWaiting()
			r.callBack()
		}
	})
	return false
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
// whoever needs the peer, or counts the sessions, dials at once. Then whoever waits is woken and,
// when the pauses were lifted, the contacts whose session was lost are called back (netcalls.go).
//
// What waits for the peer of a session that moved goes at once and in its order: the pause drawn
// after a return keeps many nodes from calling one place together, and no call is needed here. A
// relay is the way to everybody, so what goes through it keeps the pause.
func (r *Runtime) afterNetworkChange(lifted bool, moved []*session.Established) {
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
	for _, est := range moved { // after the wake, which draws the pauses
		if est.Peer != nil && est.Peer.Flags&objects.FlagRelay == 0 {
			account := NodeID(est.Peer.NodeID)
			r.RetryChat(&account)
		}
	}
	if lifted {
		r.callBack()
	}
}

// wakeWaiting ends the pauses of what waits for the network: the relays are asked to hold the
// rendezvous IDs again, what waits to be sent is due and the mailbox is asked now.
func (r *Runtime) wakeWaiting() {
	if r.relayc != nil {
		r.relayc.kickRegister()
	}
	r.RetryChat(nil)
	r.WakeMailbox()
	if cl := r.DHT(); cl != nil {
		cl.NetworkReturned()
	}
	if f := r.returnFn.Load(); f != nil {
		(*f)()
	}
}

// OnNetworkReturn sets what else is told when a change of the network wakes what waits: the parts
// above the node that keep pauses of their own.
func (r *Runtime) OnNetworkReturn(f func()) { r.returnFn.Store(&f) }
