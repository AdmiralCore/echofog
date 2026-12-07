package convlog

import "errors"

// ErrReadOnlyDevice is a write refused because this device may only read: the account's device list does not hold it
// (MULTIDEVICE-1). A listed device writes in its own lane (lane.go), so two of them make no two events of one
// (author, lane, seq).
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
