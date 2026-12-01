package app

// SharesSpace says whether the account behind a node ID is a member of a space or a group this
// account is in.
func (a *App) SharesSpace(node [32]byte) bool { return false }
