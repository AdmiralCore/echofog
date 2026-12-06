package convlog

import "errors"

// ErrReadOnlyDevice is a write refused because this device may only read: the account is open on another device that is the
// primary one (MULTIDEVICE-1). Two devices that signed with the one account key would make two events of one (author, seq).
var ErrReadOnlyDevice = errors.New("this device only reads: the account is open on another device")

// SetWriteGuard sets the check every event of this account passes before it is written: a non-nil error refuses the write
// and nothing is stored. Events that others made, and the ones this account made on another device, are taken in as ever.
// nil removes the check.
func (l *Log) SetWriteGuard(g func() error) {
	if g == nil {
		l.guard.Store(nil)
		return
	}
	l.guard.Store(&g)
}
