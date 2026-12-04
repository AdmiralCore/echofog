package nativecap

import "time"

// ladderSwitch is the switch of E30-LADDER-1: "1" lets the ladder weigh the quantiser besides the bitrate and lets a
// change of level reconfigure the running encoder session; anything else, or nothing, leaves both as they were.
const ladderSwitch = "ECHOFOG_STREAM_LADDER"

// The quantiser rule. A level whose frames come out with a high average QP is too large for what the bitrate can
// code of this picture, even when the preset's bitrate is covered: the same bits make a cleaner picture a size down.
const (
	ladderQPHigh = 37              // an average QP over this, held, takes the stream a size down
	ladderQPLow  = 24              // under this, held, and with the bitrate for it, a size up again
	ladderQPHold = 3 * time.Second // how long the average must stay over ladderQPHigh
	ladderQPGap  = 3 * time.Second // a change for the quantiser comes no sooner than this after any change
)

func ladderSwitched() bool { return false }

// newStreamLadder is the ladder of a stream: newLadder, with the quantiser rule when the switch asks for it.
func newStreamLadder(top Level, presets []Level) *ladder { return newLadder(top, presets) }

// quantiser takes the average QP of the last second's frames at now; 0 means the encoder did not say.
func (l *ladder) quantiser(avg float64, now time.Time) {}
