package convlog

// A lane is one device of an account. Every device signs with the account key; the lane in the event
// keeps their sequences, chains and version vector apart, so two devices that write at once do not
// make two events of one (author, seq) (services.md, "device lanes").

// laneLen is the length of a lane; an event without one is in lane 0.
const laneLen = 8

// SetLane sets the lane of the events this log writes from now on: f is asked at every write and
// returns laneLen bytes, or nothing for lane 0 (an account on one device). nil removes it.
func (l *Log) SetLane(f func() []byte) {
	if f == nil {
		l.lane.Store(nil)
		return
	}
	l.lane.Store(&f)
}
