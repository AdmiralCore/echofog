package node

// v2PendingBackend stands in for every v2 domain backend that is not attached: all seven stub types together.
// Every method answers ErrV2NotBuilt; a method whose signature has no error result returns the zero value,
// because a caller of that shape cannot be told. See BACKENDS.md. The stubs live in backends_v2_pending_<domain>.go.
type v2PendingBackend struct {
	v2PendingNet
	v2PendingContact
	v2PendingChat
	v2PendingGroup
	v2PendingFile
	v2PendingCall
	v2PendingVPN
}

func (v2PendingBackend) ForgetGroup(groupID string) error {
	return ErrV2NotBuilt
}
