package convsync

import "time"

// The comparisons of the spaces by the clock.
const (
	// RoundEvery is the time between two rounds over the spaces.
	RoundEvery = 10 * time.Minute
	// RoundPeers is how many members of a space one round compares with.
	RoundPeers = 3
	// PageWait is how long a page of a comparison is waited for before it is asked for again.
	PageWait = 2 * time.Minute
)
