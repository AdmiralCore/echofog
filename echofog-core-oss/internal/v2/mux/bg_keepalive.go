package mux

import (
	"encoding/binary"
	"time"

	"github.com/echofog/echofog-core/internal/v2/frame"
)

// Background keepalive (platforms.md §2): a phone in the background keeps the path to its anchor
// alive with as few radio wake-ups as the NAT allows. The interval starts at bgKeepaliveStart and
// grows by bgKeepaliveGrow after each PING that was answered (the NAT kept the mapping through the
// whole idle gap), up to bgKeepaliveCap; a PING that was not answered gives the last interval that
// worked back, and the growth stops there: that is the NAT timeout.
// Variables: a test compresses the time.
var (
	bgKeepaliveStart = 25 * time.Second
	bgKeepaliveCap   = 105 * time.Second // leaves 15 s to wait for the answer under bgDeadCap
)

// bgKeepalive is the adaptive interval of one session in the background.
type bgKeepalive struct {
	cur    time.Duration // the interval in use; zero before the first call of next
	capped bool
}

// next is the idle gap after which the next PING goes.
func (b *bgKeepalive) next() time.Duration {
	if b.cur == 0 {
		b.cur = bgKeepaliveStart
	}
	return b.cur
}

// answered records a PING that came back after an idle gap of d: the NAT held that long.
func (b *bgKeepalive) answered(d time.Duration) {
	if b.capped || d < b.cur {
		return
	}
	b.cur = min(d*3/2, bgKeepaliveCap)
}

// lost records a PING that was not answered after an idle gap of d: the interval goes back to
// the last one that worked (the start, when none did) and grows no more.
func (b *bgKeepalive) lost(d time.Duration) {
	b.capped = true
	b.cur = max(d*2/3, bgKeepaliveStart)
	if d <= bgKeepaliveStart {
		b.cur = bgKeepaliveStart
	}
}

// reset forgets what was learned: the network changed.
func (b *bgKeepalive) reset() { *b = bgKeepalive{} }

// SetBackgroundKeepalive switches the session between the background and the foreground. In the
// background the idle PING interval is adaptive (25 s, growing to 120 s while the NAT holds) and
// the idle padding train stays off; a path that carries the media of a call keeps its call timers.
// Turning it on or off forgets what was learned.
func (s *Session) SetBackgroundKeepalive(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bgOn == on {
		return
	}
	s.bgOn = on
	s.bgKA.reset()
	for _, p := range s.paths {
		p.bgAsked = 0
		if on {
			p.keepalive = s.bgKA.next()
		} else {
			p.keepalive = s.drawKeepalive()
		}
	}
}

// bgLearn feeds the outcome of a keepalive PING of the background into the interval.
func (s *Session) bgLearn(gap time.Duration, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.bgOn {
		return
	}
	if ok {
		s.bgKA.answered(gap)
	} else {
		s.bgKA.lost(gap)
	}
}

// BackgroundKeepalive reports whether the session is in the background mode.
func (s *Session) BackgroundKeepalive() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.bgOn
}

// CarriesCall reports whether the media of a call goes on the session now, on any path.
func (s *Session) CarriesCall() bool {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, p := range s.paths {
		if !p.isDead() && now.Sub(time.Unix(0, p.lastDgram.Load())) < callMedia {
			return true
		}
	}
	return false
}

// pathDeadAfter is the silence after which a path is abandoned: in the background at least two
// keepalive gaps, so that a path is not given up before it was asked.
func pathDeadAfter(dead time.Duration, bg bool, gap time.Duration) time.Duration {
	if bg {
		return max(dead, gap*5/2)
	}
	return dead
}

// pathDeadLocked (s.mu held) is pathDeadAfter for p, on whichever side the background is.
func (s *Session) pathDeadLocked(p *path) time.Duration {
	if s.peerQuiet > 0 {
		return pathDeadAfter(s.cfg.Timers.PathDead, true, s.peerQuiet)
	}
	return pathDeadAfter(s.cfg.Timers.PathDead, s.bgOn, p.keepalive)
}

// setPeerQuiet takes the peer's STANDBY. The gap it names is kept within what this side allows.
func (s *Session) setPeerQuiet(gap time.Duration) {
	if gap > 0 {
		gap = min(max(gap, 25*time.Second), 120*time.Second)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.peerQuiet = gap
}

// tellStandby says on p, once for each change, whether this side is in the background (STANDBY).
func (s *Session) tellStandby(p *path) {
	s.mu.Lock()
	on := s.bgOn
	if p.toldStandby == on || p.unproven {
		s.mu.Unlock()
		return
	}
	p.toldStandby = on
	s.mu.Unlock()
	var v [2]byte
	if on {
		binary.BigEndian.PutUint16(v[:], uint16(max(bgKeepaliveCap, time.Second)/time.Second))
	}
	if p.ctrl.WriteFrame(frame.TypeStandby, frame.FlagIgnorable, v[:]) != nil {
		s.mu.Lock()
		p.toldStandby = !on // again at the next tick
		s.mu.Unlock()
	}
}

// bgDeadCap is the longest a phone in the background takes to give up a path that fell silent.
var bgDeadCap = 120 * time.Second

// bgAnswerWait is how long the answer to a keepalive PING of the background is waited for, after a silence of gap: the
// path is given up two gaps after the last it was heard, and no later than bgDeadCap.
func bgAnswerWait(gap time.Duration) time.Duration { return min(2*gap, bgDeadCap) - gap }

// bgUnanswered (s.mu held) says whether the keepalive PING of the background on p has had no answer for too long.
// Anything authenticated that came since counts as the answer.
func (s *Session) bgUnanswered(p *path, now time.Time) bool {
	return s.bgOn && p.bgAsked != 0 && p.lastRecv.Load() < p.bgAsked && !s.callOnDirectLocked(p, now) &&
		now.Sub(time.Unix(0, p.bgAsked)) >= p.bgWait
}
