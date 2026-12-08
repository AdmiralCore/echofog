package main

import (
	"sync"

	"github.com/echofog/echofog-core/internal/services/call"
)

// The bot's answer to ref_invalidate (--ref-recovery): in place of a keyframe the next frame is a P
// frame of a given size, marked a recovery frame as the capture marks it. The window is the NVIDIA
// encoder's with a buffer of 8: further back than 14 frames, or past a keyframe, it cannot.

const (
	slRefWindow = 14
	slRefDeep   = 12 // the depth up to which the recovery picture was measured within VMAF 3.2 of a clean one
)

type slRef struct {
	mu       sync.Mutex
	fps      int
	given    int // frames made
	lastKey  int
	pending  bool
	base     int
	Asked    uint64
	Refused  uint64
	PastKey  uint64 // refused because a keyframe is newer than what the viewer has
	Deep     uint64 // answered from further back than slRefDeep frames
	Sent     uint64 // recovery frames
	MaxDepth int
}

func (r *slRef) ts(i int) uint32 { return uint32(uint64(i) * 90000 / uint64(r.fps)) }

func (r *slRef) invalidate(after uint32) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.Asked++
	for i := r.given - 1; i >= 0 && r.given-1-i <= slRefWindow; i-- {
		if int32(after-r.ts(i)) >= 0 {
			if !r.pending || i < r.base {
				r.pending, r.base = true, i
			}
			depth := r.given - 1 - i
			r.MaxDepth = max(r.MaxDepth, depth)
			if depth > slRefDeep {
				r.Deep++
			}
			return true
		}
		if i == r.lastKey {
			r.PastKey++
			break
		}
	}
	r.Refused++
	return false
}

// next takes the next frame to be made, a keyframe when key: whether it is to be a recovery frame,
// and the timestamp it then goes on from.
func (r *slRef) next(key bool) (base uint32, recovery bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	i := r.given
	r.given++
	if key {
		r.lastKey, r.pending = i, false
		return 0, false
	}
	if !r.pending {
		return 0, false
	}
	r.pending = false
	r.Sent++
	return r.ts(r.base), true
}

func (r *slRef) counters() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return map[string]any{"asked": r.Asked, "refused": r.Refused, "past_key": r.PastKey, "frames": r.Sent, "deep": r.Deep, "max_depth": r.MaxDepth}
}

// slRecEncoder is the bot's encoder when it can recover.
type slRecEncoder struct{ *slEncoder }

func (e slRecEncoder) RefRecovery() bool                { return true }
func (e slRecEncoder) InvalidateRefs(after uint32) bool { return e.ref.invalidate(after) }

var _ call.RefEncoder = slRecEncoder{}
