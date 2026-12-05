package nativecap

import "time"

// recMark says that a frame refers to no picture newer than the one encoded at base.
type recMark struct {
	set  bool
	base time.Duration
}

// refState is what an encoder keeps of the pictures it was given, so that it can be told to code
// without the newest of them.
type refState struct{}

// dpbFrames is the decoded picture buffer asked of an encoder of a width x height stream.
func dpbFrames(width, height int) int { return 0 }

// refWindow is how many of the newest frames may be dropped with a buffer of dpb.
func refWindow(dpb int) int { return 0 }

// rtpTicks is a frame time as an RTP timestamp offset (90 kHz).
func rtpTicks(pts time.Duration) uint32 { return uint32(pts / (time.Second / 90000)) }

func (r *refState) plan(after uint32, rtpOf func(time.Duration) uint32, window int) (drop []time.Duration, base time.Duration, ok bool) {
	return nil, 0, false
}

func (r *refState) dropped(drop []time.Duration, base time.Duration) {}

func (r *refState) given(pts time.Duration, key bool) recMark { return recMark{} }

func (r *refState) came(pts time.Duration, key, layered bool, tid uint8, m recMark) recMark {
	return recMark{}
}
