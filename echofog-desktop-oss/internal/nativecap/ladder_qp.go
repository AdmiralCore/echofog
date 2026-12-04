package nativecap

import (
	"os"
	"time"
)

// ladderSwitch is the switch of E30-LADDER-1: "1" lets the ladder weigh the quantiser besides the bitrate and lets a
// change of level reconfigure the running encoder session; anything else, or nothing, leaves both as they were.
const ladderSwitch = "ECHOFOG_STREAM_LADDER"

// The quantiser rule. A level whose frames come out with a high average QP is too large for what the bitrate can
// code of this picture, even when the preset's bitrate is covered: the same bits make a cleaner picture a size down.
// The thresholds come from 2160p60 and 1440p60 of the same clips at 35 and 22 Mbit/s, scored at 2160p: from an average
// QP of 39 on, the smaller picture scored about the same on average and 2 to 4 points better in its worst frames. The size under it
// codes the same second 6 to 11 QP lower, so under ladderQPLow there the larger one is back in the middle thirties.
const (
	ladderQPHigh = 38              // an average QP over this, held, takes the stream a size down
	ladderQPLow  = 24              // under this, held, and with the bitrate for it, a size up again
	ladderQPHold = 3 * time.Second // how long the average must stay over ladderQPHigh
	ladderQPGap  = 3 * time.Second // a change for the quantiser comes no sooner than this after any change
)

func ladderSwitched() bool { return os.Getenv(ladderSwitch) == "1" }

// newStreamLadder is the ladder of a stream: newLadder, with the quantiser rule when the switch asks for it.
func newStreamLadder(top Level, presets []Level) *ladder {
	l := newLadder(top, presets)
	l.quality = ladderSwitched()
	return l
}

func pixels(v Level) int { return v.Width * v.Height }

// allows reports whether the quantiser rule lets the stream go out at v.
func (l *ladder) allows(v Level) bool { return l.cap == 0 || pixels(v) <= l.cap }

// take makes v the level sent from now on. What the quantiser said was said of the old one.
func (l *ladder) take(v Level, now time.Time) {
	l.at, l.changed = v, now
	l.since, l.overQP, l.underQP = time.Time{}, time.Time{}, time.Time{}
}

// quantiser takes the average QP of the last second's frames at now; 0 means the encoder did not say.
func (l *ladder) quantiser(avg float64, now time.Time) {
	hold := func(since *time.Time, holds bool) {
		switch {
		case !holds:
			*since = time.Time{}
		case since.IsZero():
			*since = now
		}
	}
	hold(&l.overQP, l.quality && avg > ladderQPHigh)
	hold(&l.underQP, l.quality && avg > 0 && avg < ladderQPLow)
}

// sizeDown is the heaviest usable level of fewer pixels at the frame rate sent now: the quantiser rule never
// costs frames.
func (l *ladder) sizeDown() (Level, bool) {
	for _, v := range l.usable() {
		if v.FPS == l.at.FPS && pixels(v) < pixels(l.at) {
			return v, true
		}
	}
	return Level{}, false
}

// sizeUp is the next size above the one sent now, at its frame rate.
func (l *ladder) sizeUp() (Level, bool) {
	var up Level
	for _, v := range l.usable() {
		if v.FPS == l.at.FPS && pixels(v) > pixels(l.at) && (up.Width == 0 || pixels(v) < pixels(up)) {
			up = v
		}
	}
	return up, up.Width != 0
}

// forQuantiser moves the stream a size down when the average QP stayed high, and a size up again when it stayed low
// as long as a climb waits and the rate covers the larger size.
func (l *ladder) forQuantiser(kbps int, now time.Time) (Level, bool) {
	if !l.quality || now.Sub(l.changed) < ladderQPGap {
		return Level{}, false
	}
	if !l.overQP.IsZero() && now.Sub(l.overQP) >= ladderQPHold {
		v, ok := l.sizeDown()
		if !ok {
			return Level{}, false
		}
		if now.Sub(l.climbedForQuantiser) < ladderBounce {
			l.wait = min(2*l.wait, ladderMaxClimb)
		}
		l.cap = pixels(v)
		l.take(v, now)
		return v, true
	}
	if l.cap == 0 || pixels(l.at) != l.cap || l.underQP.IsZero() || now.Sub(l.underQP) < l.wait {
		return Level{}, false
	}
	v, ok := l.sizeUp()
	if !ok || float64(kbps) < ladderFit*float64(v.Kbps) {
		return Level{}, false
	}
	l.cap = pixels(v)
	if v.Width == l.all[0].Width && v.Height == l.all[0].Height {
		l.cap = 0
	}
	l.climbedForQuantiser = now
	l.take(v, now)
	return v, true
}
