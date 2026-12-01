package node

// WakeMailbox ends the pause of the mailbox fetch loop, so that it looks at the queues now. A phone
// calls for it when something the pause did not foresee changed: the network came back
// (NetworkChanged does it itself). A suspended node still fetches nothing.
func (r *Runtime) WakeMailbox() {
	select {
	case r.mailWake <- struct{}{}:
	default: // a wake is already waiting
	}
}
