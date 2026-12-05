package media

import (
	"encoding/binary"
	"log/slog"
	"slices"
	"time"

	"github.com/echofog/echofog-core/pkg/videolayer"
)

// Recovery of a stream after a loss in its base without a keyframe (services.md 9.1). The whole
// gate (wholegate.go) holds what follows the hole. When the NACK has had refNackTime to repair it
// (and, while the stream comes with parity, the time the NACK may wait for it),
// the parent is asked, with ref_invalidate, to have the broadcaster code on without the pictures
// after the last one had whole: at most once in refAskGap and refAsks times a hole. An ask that
// would reach the encoder with more newer frames than its window is not made: a keyframe is asked
// for at once. A viewer behind a relay does not see the hop beyond it: it keeps a wider margin, and
// past that lets the loss go the way it went without recovery, as it does for refPause after
// refRefusals waits in a row that it asked in and a keyframe or nothing ended. A recovery frame that refers to nothing newer than that picture, or a keyframe, ends
// the wait. After max(refMinWait, 2·RTT+100 ms) with neither — or, on a long path, once an answer to
// the first ask had its time — a keyframe is asked for and the hole is passed as before.

const (
	refAsks    = 3
	refAskGap  = 100 * time.Millisecond // the least between two asks for a stream, and no less than an RTT
	refMinWait = 300 * time.Millisecond
	refNackMin = 60 * time.Millisecond // the least a NACK is given to repair a loss before an ask
	refSpare   = 50 * time.Millisecond // what an answer is given over its round trip
	refFrames  = 14                    // the frames an encoder can leave out, when nothing says

	refRefusals = 2 // asked waits in a row without a recovery frame that stop the asks
	refPause    = 2 * time.Second
)

// refNackTime is how long after a hole shows the first ask for it is made, with no parity: the NACK
// goes after nackDelay and is given a round trip and a half, refNackMin at least.
func refNackTime(rtt time.Duration) time.Duration { return nackDelay + max(rtt*3/2, refNackMin) }

// refWait is what a gate keeps of its stream's recovery.
type refWait struct {
	after     uint32 // the RTP timestamp of the newest frame given whole with what it refers to
	haveAfter bool
	run       bool // the frame of the last unit given has had no hole so far
	// chained: a keyframe has been given whole, and no hole of the base passed since. Without it
	// no frame is whole with what it refers to, and only a keyframe makes it so: a webview given a
	// hole decodes nothing more until one.
	chained bool

	lastTS uint32 // the RTP timestamp of the last frame headed in order
	step   uint32 // RTP ticks from a frame to the next one, smoothed over what was given; 0: not known

	waiting bool
	since   time.Time // when the first unit after the hole waited for came
	keyed   bool      // a keyframe was asked for this wait: its ask would have passed the window
	old     bool      // this wait goes as one did without recovery: no asks, no keyframe before its end
	asks    int
	lastAsk time.Time
	wake    time.Time // when to look again

	passing   bool // the hole before the frame passFrame was given up on
	passFrame uint32
	gaveUp    time.Time

	refusals    int // asked waits in a row that no recovery frame ended
	pausedUntil time.Time
}

// refPath is what a stream's gate goes by to ask for a recovery.
type refPath struct {
	rtt    time.Duration // the time a NACK takes to be answered: the round trip to the parent
	window int           // the frames the stream's encoder can leave out
	behind bool          // a relay is between the broadcaster and us
	late   time.Duration // how much later a NACK may go, waiting for parity (nackwait.go)
}

// refPathLocked is what the gate of a stream goes by; d.mu must be held.
func (d *MediaDispatcher) refPathLocked(streamID string) refPath {
	p := refPath{rtt: d.rtt[streamID], window: d.refWindowLocked(streamID), behind: d.refBehind[streamID]}
	if d.parity[streamID].active(time.Now()) {
		p.late = parityHold - nackDelay
	}
	return p
}

type refDo int

const (
	refNothing refDo = iota
	refWaits         // the front of what is held waits for a recovery
	refHurries       // a recovery frame is held behind a hole further on
	refJumps         // the front is at the hole and a recovery frame is held: step.at
	refPassed        // the hole at the front was given up on: the front is to be looked at again
)

type refStepped struct {
	do refDo
	at int
}

func rtpTime(pkt []byte) uint32 {
	if len(pkt) < 12 {
		return 0
	}
	return binary.BigEndian.Uint32(pkt[4:8])
}

// noteGiven follows the frames given, to name the newest one given whole; g.mu must be held, and
// g.lastSeq and g.last still be the unit before h.
func (g *wholeGate) noteGiven(h heldUnit) {
	switch {
	case h.lay.mark.Index == 0:
		if g.started && g.last.marked && h.p.Seq == g.lastSeq+1 {
			g.noteStep(rtpTime(h.p.Payload) - g.ref.lastTS)
		}
		g.ref.run, g.ref.lastTS = true, rtpTime(h.p.Payload)
	case !g.continues(h):
		g.ref.run = false
	}
	if g.ref.run && h.lay.mark.Index == h.lay.mark.Count-1 {
		g.ref.chained = g.ref.chained || h.lay.mark.Key
		if g.ref.chained {
			g.ref.after, g.ref.haveAfter = rtpTime(h.p.Payload), true
		}
	}
}

// noteStep folds in the ticks between two frames given one right after the other.
func (g *wholeGate) noteStep(d uint32) {
	switch {
	case d == 0 || d > 90_000/2: // a still picture, or nothing to go by
	case g.ref.step == 0:
		g.ref.step = d
	default:
		g.ref.step = (3*g.ref.step + d) / 4
	}
}

// pastWindow reports whether an ask made now would reach the encoder with more than window frames
// newer than the one it names: those seen, and those made during the round trip.
func (g *wholeGate) pastWindow(seen uint32, rtt time.Duration, window int) bool {
	if g.ref.step == 0 {
		return false // the encoder judges
	}
	ticks := int64(int32(seen-g.ref.after)) + int64(rtt*90_000/time.Second)
	// half a frame of slack for the uneven times of a capture
	return ticks > int64(window)*int64(g.ref.step)+int64(g.ref.step)/2
}

// pastMargin reports whether an ask made now, behind a relay, has too little of the window left:
// what was seen, a round trip and a half of our own hop and a frame more must be inside it.
func (g *wholeGate) pastMargin(seen uint32, rtt time.Duration, window int) bool {
	if g.ref.step == 0 {
		return false // the relay and the encoder judge
	}
	ticks := int64(int32(seen-g.ref.after)) + int64(rtt*3/2*90_000/time.Second) + int64(g.ref.step)
	return ticks >= int64(window)*int64(g.ref.step)
}

// refAnswered counts what ended a wait that was asked in; g.mu must be held.
func (d *MediaDispatcher) refAnswered(g *wholeGate, k sourceKey, recovered bool, now time.Time) {
	if g.ref.asks == 0 {
		return
	}
	g.ref.asks = 0
	if recovered {
		g.ref.refusals = 0
		return
	}
	if g.ref.refusals++; g.ref.refusals < refRefusals {
		return
	}
	g.ref.refusals, g.ref.pausedUntil = 0, now.Add(refPause)
	d.log.Info("Stream event", "event", "ref-pause", "stream", k.streamID, "seconds", int(refPause/time.Second))
}

// continues reports whether h goes on the frame of the last unit given, right after it.
func (g *wholeGate) continues(h heldUnit) bool {
	return g.started && g.last.marked && g.last.frame == h.lay.frame && h.p.Seq == g.lastSeq+1
}

// complete reports whether the held unit at i heads a frame whose every unit is held.
func (g *wholeGate) complete(i int) bool {
	h := g.held[i]
	n := int(h.lay.mark.Count)
	return h.lay.mark.Index == 0 && len(g.held) >= i+n && g.held[i+n-1].p.Seq == h.p.Seq+uint32(n-1)
}

// baseHole is the first held unit that units of the base, or of unknown layers, are missing
// before; -1: none.
func (g *wholeGate) baseHole() int {
	seq, lay := g.lastSeq, g.last
	for i, h := range g.held {
		if cands, missing := layerGap(seq, lay, h.p.Seq, h.lay); missing > 0 && !(len(cands) <= maxTrackedGap && upperOnly(lay, h.lay)) {
			return i
		}
		seq, lay = h.p.Seq, h.lay
	}
	return -1
}

// recoveryFrom is the first held frame from i on that can be decoded without what is missing: whole,
// and a keyframe or a recovery frame referring to nothing newer than what was given whole.
func (g *wholeGate) recoveryFrom(i int) int {
	for ; i < len(g.held); i++ {
		if !g.complete(i) {
			continue
		}
		h := g.held[i]
		if h.lay.mark.Key {
			return i
		}
		if base, ok := videolayer.FindRecovery(h.p.Payload); ok && g.ref.haveAfter && int32(g.ref.after-base) >= 0 {
			return i
		}
	}
	return -1
}

// refStep looks at the first hole of the base among what is held, asks for a recovery when it is
// time to, and says what the gate is to do; g.mu must be held. g.ref.wake is set while a hole waits.
func (d *MediaDispatcher) refStep(g *wholeGate, k sourceKey, path refPath) refStepped {
	rtt := path.rtt
	j := g.baseHole()
	if j < 0 {
		g.ref.waiting = false
		return refStepped{do: refNothing}
	}
	// the front is at the hole when nothing held before it can be given first: the hole is before the
	// first unit held, or at the end of or inside the first frame held
	front := j == 0 || g.held[j-1].lay.frame == g.held[0].lay.frame && !g.complete(0)
	if r := g.recoveryFrom(j); r >= 0 {
		if front {
			return refStepped{refJumps, r}
		}
		return refStepped{do: refHurries}
	}
	now := time.Now()
	if at := g.held[j].at; !g.ref.waiting || at.After(g.ref.since) {
		g.ref.waiting, g.ref.since, g.ref.asks, g.ref.keyed = true, at, 0, false
		g.ref.old = now.Before(g.ref.pausedUntil)
	}
	nack := refNackTime(rtt) + path.late
	deadline := g.ref.since.Add(max(refMinWait, 2*rtt+100*time.Millisecond, nack+rtt+refSpare))
	if !now.Before(deadline) || len(g.held) > maxHeldUnits {
		if front {
			d.refGiveUp(g, k, j, now)
			return refStepped{do: refPassed}
		}
		return refStepped{do: refHurries}
	}
	g.ref.wake = deadline
	if g.ref.haveAfter && !g.ref.keyed && !g.ref.old && g.ref.asks < refAsks {
		next := g.ref.since.Add(nack)
		if !g.ref.lastAsk.IsZero() {
			if t := g.ref.lastAsk.Add(max(refAskGap, rtt)); t.After(next) {
				next = t
			}
		}
		if !now.Before(next) {
			seen := rtpTime(g.held[len(g.held)-1].p.Payload)
			switch {
			case path.behind && g.pastMargin(seen, rtt, path.window):
				g.ref.old = true
			case !path.behind && g.pastWindow(seen, rtt, path.window):
				g.ref.keyed, g.ref.gaveUp = true, now
				d.refKeyframe(k, "Too far behind for a recovery frame, asking for a keyframe")
			default:
				g.ref.asks++
				g.ref.lastAsk = now
				d.askRef(k.streamID, g.ref.after, seen)
			}
			next = now.Add(max(refAskGap, rtt))
		}
		if !g.ref.keyed && !g.ref.old && g.ref.asks < refAsks && next.Before(g.ref.wake) {
			g.ref.wake = next
		}
	}
	if front {
		return refStepped{do: refWaits}
	}
	return refStepped{do: refNothing}
}

// askRef counts an ask and hands it on, off the gate's lock.
func (d *MediaDispatcher) askRef(streamID string, after, seen uint32) {
	d.mu.Lock()
	if d.forgotten[streamID] {
		d.mu.Unlock()
		return
	}
	d.streamLocked(streamID).RefAsked++
	cb := d.OnRefInvalidate
	d.mu.Unlock()
	if cb != nil {
		go cb(streamID, after, seen)
	}
}

// refGiveUp passes the hole before held[j] as it was passed before there was a recovery: a keyframe
// is asked for, and what comes goes on; g.mu must be held.
func (d *MediaDispatcher) refGiveUp(g *wholeGate, k sourceKey, j int, now time.Time) {
	h := g.held[j]
	d.refAnswered(g, k, false, now)
	again := now.Sub(g.ref.gaveUp) < refMinWait
	g.ref.passing, g.ref.passFrame, g.ref.waiting = true, h.lay.frame, false
	g.ref.haveAfter, g.ref.chained, g.ref.run, g.ref.gaveUp = false, false, false, now
	if j > 0 {
		d.release(g, k, j) // the head of the frame the hole is in
	}
	g.lastSeq = h.p.Seq - 1
	if again || g.ref.keyed {
		return // the keyframe asked for is on its way
	}
	d.refKeyframe(k, "No recovery frame in time, asking for a keyframe")
}

// refKeyframe asks for a keyframe where a recovery frame will not do.
func (d *MediaDispatcher) refKeyframe(k sourceKey, why string) {
	d.mu.Lock()
	if d.forgotten[k.streamID] {
		d.mu.Unlock()
		return
	}
	d.streamLocked(k.streamID).RefFallback++
	d.mu.Unlock()
	d.lim.Log(d.log, slog.LevelWarn, "ref:"+k.streamID, why, "stream", k.streamID)
	go d.reportVideoLoss(k.streamID, k.broadcaster)
}

// jump leaves out everything before the recovery frame held at i and gives it; g.mu must be held.
func (d *MediaDispatcher) jump(g *wholeGate, k sourceKey, i int) {
	h := g.held[i]
	_, missing := layerGap(g.lastSeq, g.last, h.p.Seq, h.lay)
	g.held = slices.Delete(g.held, 0, i)
	if missing > 0 {
		g.leaveOut(g.lastSeq+1, h.p.Seq-1, uint16(missing))
	}
	g.lastSeq = h.p.Seq - 1
	g.skipUpper, g.ref.waiting, g.ref.passing = false, false, false
	d.refAnswered(g, k, !h.lay.mark.Key, time.Now())
	d.mu.Lock()
	if !d.forgotten[k.streamID] {
		d.streamLocked(k.streamID).RefRecovered++
	}
	d.mu.Unlock()
	d.release(g, k, int(h.lay.mark.Count))
}
