package node

// AttachV2CallNames tells the call backend how this device names an account and what picture it shows
// for it. The roster carries both beside each member whose account it knows.
func (n *NodeApi) AttachV2CallNames(card func(node string) (string, []byte)) {
	if b, ok := n.backends.call.(*v2CallBackend); ok {
		b.mu.Lock()
		b.names = card
		b.mu.Unlock()
	}
}
