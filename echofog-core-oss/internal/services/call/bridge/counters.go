package bridge

// Counters is what went into the bridge to the window since it was made: units of remote media it
// was given, those it could not play, and the restarts of its link.
type Counters struct {
	Units, Dropped, Restarts uint64
}
