package media

import "time"

const (
	// parityHold is the longest a NACK waits for the parity of the lost unit's block: no block stays open longer.
	parityHold = fecGroupAge
	// parityRecent is how long after a stream's last parity it is taken to go out with parity.
	parityRecent = time.Second
	paritySpans  = 64
)

// paritySeen is what a stream's parities told a receiver lately.
type paritySeen struct{}

// note takes a parity that came, of a block of the units first to last.
func (s *paritySeen) note(first, last uint32, now time.Time) {}

// active reports whether the stream goes out with parity.
func (s *paritySeen) active(now time.Time) bool { return false }

// mayAsk reports whether unit seq, in a gap that showed at gapAt, may be asked for.
func (s *paritySeen) mayAsk(seq uint32, gapAt, now time.Time) bool { return true }
