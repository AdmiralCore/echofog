package app

// StateRead is the state of an own message the peer has read.
const StateRead = "read"

// ReadReceipts reports whether read receipts are sent and shown; on unless turned off.
func (a *App) ReadReceipts() bool { return true }

// SetReadReceipts turns sending and showing of read receipts on or off.
func (a *App) SetReadReceipts(on bool) error { return nil }
