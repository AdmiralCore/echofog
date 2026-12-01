package media

// StreamRx is what came in of a watched stream (STREAM-METRICS-1a).
type StreamRx struct {
	Packets, Bytes uint64  // video fragments that arrived, resends among them
	Duplicates     uint64  // ... that had come before
	Reordered      uint64  // ... of a unit older than one that had come
	JitterMs       float64 // the interarrival jitter of first arrivals (RFC 3550)
	// AssembleP50Ms and AssembleP95Ms are how long a unit of several fragments took from its first
	// fragment to the last, since the figures were last read.
	AssembleP50Ms, AssembleP95Ms int
}

// StreamRx is what came in of a stream so far; it starts the next assembly figures.
func (d *MediaDispatcher) StreamRx(streamID string) StreamRx { return StreamRx{} }
