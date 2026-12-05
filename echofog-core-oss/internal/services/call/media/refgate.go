package media

import (
	"encoding/binary"
	"log/slog"
	"slices"
	"time"

	"github.com/echofog/echofog-core/pkg/videolayer"
)

// Recovery of a stream after a loss in its base without a keyframe (services.md 9.1). The whole
// gate (wholegate.go) holds what follows the hole. After a NACK has had its chance the parent is
// asked, with ref_invalidate, to have the broadcaster code on without the pictures after the last
// one had whole: at most once in refAskGap and refAsks times a hole. A recovery frame that refers to
// nothing newer than that picture, or a keyframe, ends the wait. After max(refMinWait, 2·RTT+100 ms)
// with neither, a keyframe is asked for and the hole is passed as before.

const (
	refAsks    = 3
	refAskGap  = 100 * time.Millisecond // the least between two asks for a stream, and no less than an RTT
	refMinWait = 300 * time.Millisecond
)

// refWait is what a gate keeps of its stream's recovery.
type refWait struct {
	after     uint32 // the RTP timestamp of the newest frame given whole with what it refers to
	haveAfter bool
	run       bool // the frame of the last unit given has had no hole so far
	// chained: a keyframe has been given whole, and no hole of the base passed since. Without it
	// no frame is whole with what it refers to, and only a keyframe makes it so: a webview given a
	// hole decodes nothing more until one.
	chained bool

	waiting bool
	since   time.Time // when the first unit after the hole waited for came
	asks    int
	lastAsk time.Time
	wake    time.Time // when to look again

	passing   bool // the hole before the frame passFrame was given up on
	passFrame uint32
	gaveUp    time.Time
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
		g.ref.run = true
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
func (d *MediaDispatcher) refStep(g *wholeGate, k sourceKey, retry, rtt time.Duration) refStepped {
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
		g.ref.waiting, g.ref.since, g.ref.asks = true, at, 0
	}
	deadline := g.ref.since.Add(max(refMinWait, 2*rtt+100*time.Millisecond))
	if !now.Before(deadline) || len(g.held) > maxHeldUnits {
		if front {
			d.refGiveUp(g, k, j, now)
			return refStepped{do: refPassed}
		}
		return refStepped{do: refHurries}
	}
	g.ref.wake = deadline
	if g.ref.haveAfter && g.ref.asks < refAsks {
		next := g.ref.since.Add(retry) // the first NACK has had its chance
		if !g.ref.lastAsk.IsZero() {
			if t := g.ref.lastAsk.Add(max(refAskGap, rtt)); t.After(next) {
				next = t
			}
		}
		if !now.Before(next) {
			g.ref.asks++
			g.ref.lastAsk = now
			d.askRef(k.streamID, g.ref.after, rtpTime(g.held[len(g.held)-1].p.Payload))
			next = now.Add(max(refAskGap, rtt))
		}
		if g.ref.asks < refAsks && next.Before(g.ref.wake) {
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
	again := now.Sub(g.ref.gaveUp) < refMinWait
	g.ref.passing, g.ref.passFrame, g.ref.waiting = true, h.lay.frame, false
	g.ref.haveAfter, g.ref.chained, g.ref.run, g.ref.gaveUp = false, false, false, now
	if j > 0 {
		d.release(g, k, j) // the head of the frame the hole is in
	}
	g.lastSeq = h.p.Seq - 1
	if again {
		return // the keyframe asked for a moment ago is on its way
	}
	d.mu.Lock()
	if d.forgotten[k.streamID] {
		d.mu.Unlock()
		return
	}
	d.streamLocked(k.streamID).RefFallback++
	d.mu.Unlock()
	d.lim.Log(d.log, slog.LevelWarn, "ref:"+k.streamID, "No recovery frame in time, asking for a keyframe", "stream", k.streamID)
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
	d.mu.Lock()
	if !d.forgotten[k.streamID] {
		d.streamLocked(k.streamID).RefRecovered++
	}
	d.mu.Unlock()
	d.release(g, k, int(h.lay.mark.Count))
}
