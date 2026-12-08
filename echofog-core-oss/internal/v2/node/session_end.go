package node

// SessionEnd returns the channel that closes when the node's live session with the device ends. ok is
// false when the node holds none. The session table keeps an ended or going-away session until it
// sweeps or replaces it, and Status lists it; such a session does not count here. Nothing is dialed.
//
// The channel tells of the end only: a session told to go away stops counting at once, and its
// channel closes when it has drained.
func (r *Runtime) SessionEnd(peer DeviceID) (end <-chan struct{}, ok bool) {
	r.mu.Lock()
	table := r.table
	r.mu.Unlock()
	if table == nil {
		return nil, false
	}
	est := table.ByPeer([32]byte(peer))
	if est == nil {
		return nil, false
	}
	return est.Session.Done(), true
}
