package media

import (
	"math"
	"sync"
	"time"
)

// StreamRx is what came in of a watched stream (STREAM-METRICS-1a).
type StreamRx struct {
	Packets, Bytes uint64  // video fragments that arrived, resends among them
	Duplicates     uint64  // ... that had come before
	Reordered      uint64  // ... of a unit older than one that had come
	JitterMs       float64 // the interarrival jitter of first arrivals (RFC 3550)
	// AssembleP50Ms and AssembleP95Ms are how long a unit of several fragments took from its first
	// fragment to the last, since the figures were last read: the upper edge of the bucket.
	AssembleP50Ms, AssembleP95Ms int
}

// assembleEdges are the buckets of the assembly times, milliseconds; what is longer than the last
// counts as that.
var assembleEdges = [...]int{5, 10, 20, 50, 100, 200, 500, 1000, 2000}

type arrivals struct {
	StreamRx
	started    bool
	highest    uint32
	lastAt     time.Time // of the last first arrival, and what it was stamped with
	lastTs     uint32
	assembled  [len(assembleEdges)]uint32
	nAssembled uint32
}

// rxStats keeps what came in of each watched stream. Its lock is a leaf: nothing is taken under it.
type rxStats struct {
	mu      sync.Mutex
	streams map[string]*arrivals
}

func (s *rxStats) of(streamID string) *arrivals {
	if s.streams == nil {
		s.streams = make(map[string]*arrivals)
	}
	a := s.streams[streamID]
	if a == nil {
		a = &arrivals{}
		s.streams[streamID] = a
	}
	return a
}

// arrived counts a video fragment as it came, before anything is made of it.
func (s *rxStats) arrived(p *MediaPacket, size int, dup bool, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.of(p.StreamID)
	a.Packets++
	a.Bytes += uint64(size)
	if dup {
		a.Duplicates++
		return
	}
	if a.started && int32(p.Seq-a.highest) < 0 {
		a.Reordered++
		return // late or sent again: its time tells nothing of the line's jitter
	}
	a.started, a.highest = true, p.Seq
	if !a.lastAt.IsZero() {
		diff := float64(now.Sub(a.lastAt).Microseconds())/1000 - float64(int32(p.Timestamp-a.lastTs))
		a.JitterMs += (math.Abs(diff) - a.JitterMs) / 16
	}
	a.lastAt, a.lastTs = now, p.Timestamp
}

// whole counts how long a unit took to come together.
func (s *rxStats) whole(streamID string, took time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.streams[streamID]
	if !ok {
		return // not a stream watched here
	}
	i := 0
	for i < len(assembleEdges)-1 && took >= time.Duration(assembleEdges[i])*time.Millisecond {
		i++
	}
	a.assembled[i]++
	a.nAssembled++
}

// drop forgets a stream.
func (s *rxStats) drop(streamID string) {
	s.mu.Lock()
	delete(s.streams, streamID)
	s.mu.Unlock()
}

// percentile is the edge of the bucket the p-th of a hundred units fell into.
func (a *arrivals) percentile(p int) int {
	if a.nAssembled == 0 {
		return 0
	}
	rank, seen := (uint32(p)*a.nAssembled+99)/100, uint32(0)
	for i, n := range a.assembled {
		if seen += n; seen >= rank {
			return assembleEdges[i]
		}
	}
	return assembleEdges[len(assembleEdges)-1]
}

// StreamRx is what came in of a stream so far; it starts the next assembly figures.
func (d *MediaDispatcher) StreamRx(streamID string) StreamRx {
	d.arrival.mu.Lock()
	defer d.arrival.mu.Unlock()
	a, ok := d.arrival.streams[streamID]
	if !ok {
		return StreamRx{}
	}
	out := a.StreamRx
	out.AssembleP50Ms, out.AssembleP95Ms = a.percentile(50), a.percentile(95)
	a.assembled, a.nAssembled = [len(assembleEdges)]uint32{}, 0
	return out
}
