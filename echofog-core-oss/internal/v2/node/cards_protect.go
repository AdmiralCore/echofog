package node

// ProtectCards names the accounts whose cards the card book gives up last when it is over its ceiling: the contacts
// (STORE-1). Nil: none.
func (r *Runtime) ProtectCards(f func(account [32]byte) bool) {
	r.protectFn.Store(&f) // the chat directory evicts by the same rule
	r.cardBook.SetProtected(f)
}
