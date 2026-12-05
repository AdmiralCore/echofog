package nativecap

import (
	"slices"
	"time"
)

// Recovery without a keyframe (services.md 9.1 of the core): the encoder is told to code its next
// picture without the newest ones, those a viewer did not get whole, and the frame it then makes is
// marked with the picture it goes on from. refState is what of that does not depend on the encoder.

// refRingLen is how many of the newest frames given to the encoder are kept: more than any window.
const refRingLen = 32

// dpbFrames is the decoded picture buffer asked of an encoder of a width x height stream: 8
// pictures up to 2560x1440, 5 above it, where the H.264 levels allow no more.
func dpbFrames(width, height int) int {
	if width*height > 2560*1440 {
		return 5
	}
	return 8
}

// refWindow is how many of the newest frames may be dropped with a buffer of dpb: with the temporal
// layers every other frame is kept for reference. Past it the NVIDIA encoder makes an IDR by itself
// without saying so (measured: 14 frames with a buffer of 8, 8 with 5).
func refWindow(dpb int) int { return 2*dpb - 2 }

// rtpTicks is a frame time as an RTP timestamp offset (90 kHz).
func rtpTicks(pts time.Duration) uint32 { return uint32(pts / (time.Second / 90000)) }

// recMark says that a frame refers to no picture newer than the one encoded at base.
type recMark struct {
	set  bool
	base time.Duration
}

// refPic is a frame given to the encoder.
type refPic struct {
	pts  time.Duration
	key  bool
	dead bool // dropped: nothing later refers to it
}

// refState is what an encoder keeps of the pictures it was given, so that it can be told to code
// without the newest of them. It is not safe for concurrent use: the encoder's lock guards it.
type refState struct {
	ring  []refPic // oldest first, at most refRingLen
	next  recMark  // what the next frame given to the encoder is to carry
	carry recMark  // what the next frame of the base to come out is to carry
}

// plan looks for how to code without the frames newer than the RTP timestamp after (rtpOf gives a
// frame time's): those to drop and the one the next picture then goes on from. ok is false when no
// kept picture is that old, a keyframe came after it, or more than window frames are newer.
func (r *refState) plan(after uint32, rtpOf func(time.Duration) uint32, window int) (drop []time.Duration, base time.Duration, ok bool) {
	for i := len(r.ring) - 1; i >= 0 && len(r.ring)-1-i <= window; i-- {
		p := r.ring[i]
		if !p.dead && int32(after-rtpOf(p.pts)) >= 0 {
			for _, q := range r.ring[i+1:] {
				if !q.dead {
					drop = append(drop, q.pts)
				}
			}
			return drop, p.pts, true
		}
		if p.key {
			break // nothing before an IDR is left in the buffer
		}
	}
	return nil, 0, false
}

// dropped records that the encoder dropped the frames drop: the next one given to it goes on from
// base, or from an older one a drop before it left.
func (r *refState) dropped(drop []time.Duration, base time.Duration) {
	for i := range r.ring {
		if slices.Contains(drop, r.ring[i].pts) {
			r.ring[i].dead = true
		}
	}
	if !r.next.set || base < r.next.base {
		r.next = recMark{true, base}
	}
}

// given records a frame given to the encoder, key when it was asked for a keyframe, and returns the
// mark it is to carry.
func (r *refState) given(pts time.Duration, key bool) recMark {
	m := r.next
	r.next = recMark{}
	if key {
		m = recMark{}
	}
	if len(r.ring) == refRingLen {
		r.ring = slices.Delete(r.ring, 0, 1)
	}
	r.ring = append(r.ring, refPic{pts: pts, key: key})
	return m
}

// came takes a frame that came out of the encoder, with the mark given returned for it, and returns
// the mark its packets carry. When the first frame after a drop is of an upper layer, which a relay
// may leave out, the next frame of the base carries the mark too: it refers to the base only, so to
// nothing newer either. A keyframe, one the encoder made by itself too, needs none.
func (r *refState) came(pts time.Duration, key, layered bool, tid uint8, m recMark) recMark {
	if key {
		r.carry = recMark{}
		for i := range r.ring {
			if r.ring[i].pts == pts {
				r.ring[i].key = true
			}
		}
		return recMark{}
	}
	base := !layered || tid == 0
	switch {
	case m.set:
		r.carry = recMark{}
		if !base {
			r.carry = m
		}
	case r.carry.set && base:
		m, r.carry = r.carry, recMark{}
	}
	return m
}
