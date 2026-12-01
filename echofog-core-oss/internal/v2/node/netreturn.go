package node

// What follows a change of the network the platform reported (NetworkChanged): the same network
// back after a while without one counts as a change. Nothing here touches a timer of a session.

// afterNetworkChange runs once the sessions that could move have moved. A session left without a
// path is not what the node is connected by: it ends now, not when its grace is over, so that
// whoever needs the peer, or counts the sessions, dials at once. The relays are asked to hold the
// rendezvous IDs again, what waits to be sent is due and the mailbox is asked now.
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
	if r.relayc != nil {
		r.relayc.kickRegister()
	}
	r.RetryChat(nil)
	select {
	case r.fetchWake <- struct{}{}:
	default:
	}
}
