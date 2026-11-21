package node

// PanicWipe wipes the identity's key material from memory at once, so a device seized while the app
// is unlocked yields no keys from RAM. It does not change anything on disk: the encrypted identity
// remains and the same app password unlocks it again, so the node is simply locked until the user
// logs in. It is a lock, not a self-destruct; deleting the profile is what erases the data.
func (n *Node) PanicWipe() error {
	if n.identity != nil {
		n.identity.ActivatePanicButton()
	}
	return nil
}

// KeysInMemory reports whether the identity's long-term keys are held in memory: true after a login, false after
// PanicWipe. A lock that should have wiped them is checked by it (SEC-REST-1b).
func (n *Node) KeysInMemory() bool {
	return n.identity != nil && n.identity.IsUnlocked()
}
