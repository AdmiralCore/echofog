package media

import (
	"encoding/binary"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
)

// Frames of the upper layers go to the webview whole or not at all. A webview that was given a part
// of a frame waits for the rest and decodes nothing more until a keyframe; a frame above the base
// left out whole costs it only that frame (and, for a middle-layer frame, the top frame referring to
// it), as long as the packets it gets stay numbered one after another. So an upper frame waits here
// for all its packets, and everything after it with it: a repair that comes in time costs nothing,
// and past the wait of a lost unit the frame is left out and the numbers close up. Nobody is asked
// for a keyframe for it. Base frames and keyframes are not held for their own sake: a hole in the
// base stays in the numbering, as it always did.
//
// A stream whose broadcaster answers ref_invalidate (SetRefRecovery) goes whole frame by whole
// frame, base frames too, and a hole in its base is not passed: everything behind it waits while
// the parent is asked to have the broadcaster code on without what was lost (refgate.go). The
// recovery frame, or a keyframe, ends the wait: what lies before it is left out and the numbers
// close up. When neither comes in time, a keyframe is asked for and the hole is passed as before.

const (
	maxHeldUnits = 4096    // over a second of a 4K stream; past it the oldest wait is cut short
	maxUnitJump  = 1 << 15 // further from the last unit either way: the numbering starts over
	maxGoneKept  = 16
)

type heldUnit struct {
	p   MediaPacket // the unit, its payload the RTP packet
	lay unitLayer
	at  time.Time
}

type unitRange struct{ from, to uint32 }

// shiftMark is how far numbers were moved back for units before seq from, the first unit after
// some left out.
type shiftMark struct {
	from   uint32
	before uint16
}

// wholeGate is one watched source's way to the webview.
type wholeGate struct {
	mu   sync.Mutex // held while units are handed on, so that they keep their order; taken before d.mu
	dead atomic.Bool

	started   bool
	lastSeq   uint32    // the newest unit given or left out
	last      unitLayer // its layer
	held      []heldUnit
	skipUpper bool // a middle frame was left out: nothing above the base until the next base frame

	shift  uint16 // numbers moved back by the packets left out so far
	shifts []shiftMark
	gone   []unitRange // units left out: a late copy is not given

	timer *time.Timer
	due   time.Time

	forgot bool // marks have been dropped: before floor the shift is not known any more
	floor  uint32

	ref refWait
}

// upperOnly reports whether the units missing between two units of a source were all above the
// base, by the base count of their marks.
func upperOnly(last, u unitLayer) bool {
	if !last.marked || !u.marked {
		return false
	}
	n := int(int16(u.mark.L0 - last.mark.L0))
	if u.class() == capBase {
		n--
	}
	return n == 0
}

// middleMissing reports whether a middle-layer packet is among those missing between two units.
func middleMissing(last, u unitLayer) bool {
	n := int(int16(u.mark.L1-last.mark.L1)) - int(int16(u.mark.L0-last.mark.L0))
	if u.class() == capMid {
		n--
	}
	return n > 0
}

func (d *MediaDispatcher) gateFor(k sourceKey) *wholeGate {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.forgotten[k.streamID] {
		return nil
	}
	g := d.gates[k]
	if g == nil {
		if d.gates == nil {
			d.gates = make(map[sourceKey]*wholeGate)
		}
		g = &wholeGate{}
		d.gates[k] = g
	}
	return g
}

// dropGatesLocked forgets the gates of the sources drop picks, and what they hold; d.mu must be held.
func (d *MediaDispatcher) dropGatesLocked(drop func(sourceKey) bool) {
	for k, g := range d.gates {
		if drop(k) {
			g.dead.Store(true)
			delete(d.gates, k)
		}
	}
}

// throughGate takes a marked video unit on its way to the webview.
func (d *MediaDispatcher) throughGate(unit MediaPacket, lay unitLayer) {
	k := sourceKey{unit.Kind, unit.Broadcaster, unit.StreamID}
	g := d.gateFor(k)
	if g == nil {
		return
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	h := heldUnit{p: unit, lay: lay, at: time.Now()}
	if delta := int32(unit.Seq - g.lastSeq); g.started && (delta > maxUnitJump || delta < -maxUnitJump) {
		g.started, g.held, g.gone, g.shifts, g.skipUpper, g.forgot, g.ref = false, nil, nil, nil, false, false, refWait{}
	}
	if !g.started && lay.marked && lay.mark.Key && lay.mark.Index > 0 && d.RefRecovery(unit.StreamID) {
		// the stream's opening keyframe came with a later packet first: it is held until it is
		// whole and in order, or it would not count as had whole, and nothing could be recovered
		// until the next keyframe
		g.started, g.lastSeq, g.last = true, unit.Seq-uint32(lay.mark.Index)-1, unitLayer{}
	}
	switch {
	case !g.started:
		// up to the first base unit there is nothing to measure a frame against
		g.started = lay.class() == capBase
		g.noteGiven(h)
		g.lastSeq, g.last = unit.Seq, lay
		d.give(g, k, h, g.shift)
	case int32(unit.Seq-g.lastSeq) <= 0:
		if !g.isGone(unit.Seq) && !(g.forgot && int32(unit.Seq-g.floor) < 0) {
			d.give(g, k, h, g.shiftFor(unit.Seq)) // a late repair of a hole left in the numbering
		}
	default:
		i, found := slices.BinarySearchFunc(g.held, unit.Seq, func(e heldUnit, s uint32) int { return int(int32(e.p.Seq - s)) })
		if !found {
			g.held = slices.Insert(g.held, i, h)
		}
		d.advance(g, k)
	}
}

// advance gives what can be given, in order; g.mu must be held.
func (d *MediaDispatcher) advance(g *wholeGate, k sourceKey) {
	d.mu.RLock()
	wait, _ := d.lossTimingLocked(k.streamID)
	ref, rtt, window := d.refStreams[k.streamID], d.rtt[k.streamID], d.refWindowLocked(k.streamID)
	d.mu.RUnlock()
	g.ref.wake = time.Time{}
	if !ref {
		g.ref = refWait{}
	}
	for len(g.held) > 0 {
		h := g.held[0]
		over := time.Since(h.at) >= wait || len(g.held) > maxHeldUnits
		upper := h.lay.class() != capBase
		passing := false // a hole of the base given up on: its frame goes as it comes
		if ref {
			switch step := d.refStep(g, k, rtt, window); step.do {
			case refWaits:
				d.arm(g, k, g.ref.wake)
				return
			case refJumps:
				d.jump(g, k, step.at)
				continue
			case refPassed:
				continue
			case refHurries:
				over = true // a recovery frame waits behind: no more waiting for what is before it
			}
			passing = g.ref.passing && h.lay.frame == g.ref.passFrame
		}
		cands, missing := layerGap(g.lastSeq, g.last, h.p.Seq, h.lay)
		if missing > 0 {
			cut := len(cands) <= maxTrackedGap && upperOnly(g.last, h.lay)
			// a hole with base units in it is passed at once, as before, unless the frame after it
			// lacks its own head: that one waits like any incomplete frame of an upper layer
			if (cut || (upper && h.lay.mark.Index != 0)) && !over && !passing {
				d.arm(g, k, h.at.Add(wait))
				return
			}
			before := h.p.Seq - 1
			if cut {
				if middleMissing(g.last, h.lay) {
					g.skipUpper = true
				}
				g.leaveOut(g.lastSeq+1, before, uint16(missing))
			} else if upper && int32(h.lay.frame-g.lastSeq) > 0 {
				// the missing units of h's own frame are left out with it, those before stay a hole
				before = h.lay.frame - 1
			}
			g.lastSeq = before
		} else {
			g.lastSeq = h.p.Seq - 1 // whatever lies between was not for us: it takes no number
		}
		idx, count := int(h.lay.mark.Index), int(h.lay.mark.Count)
		whole := g.complete(0)
		if !upper {
			switch {
			case !ref || passing || len(g.held) > maxHeldUnits || g.continues(h):
				g.skipUpper = false
				d.release(g, k, 1)
			case whole:
				g.skipUpper = false
				d.release(g, k, count)
			default:
				d.arm(g, k, g.ref.wake) // the rest of the frame is on its way
				return
			}
			continue
		}
		if passing {
			d.release(g, k, 1)
			continue
		}
		if whole && !g.skipUpper {
			d.release(g, k, count)
			continue
		}
		if idx == 0 && !g.skipUpper && !over {
			d.arm(g, k, h.at.Add(wait))
			return
		}
		d.cutFrame(g, k)
	}
	if g.timer != nil {
		g.timer.Stop()
		g.due = time.Time{}
	}
}

// release gives the first n held units; g.mu must be held.
func (d *MediaDispatcher) release(g *wholeGate, k sourceKey, n int) {
	for _, h := range g.held[:n] {
		g.noteGiven(h)
		g.lastSeq, g.last = h.p.Seq, h.lay
		d.give(g, k, h, g.shift)
	}
	g.held = slices.Delete(g.held, 0, n)
}

// cutFrame leaves out the frame of the first held unit, from the unit after the last one given or
// left out to the frame's last; g.mu must be held.
func (d *MediaDispatcher) cutFrame(g *wholeGate, k sourceKey) {
	h := g.held[0]
	end := h.lay.frame + uint32(h.lay.mark.Count) - 1
	n := 0
	for n < len(g.held) && int32(g.held[n].p.Seq-end) <= 0 {
		n++
	}
	g.held = slices.Delete(g.held, 0, n)
	g.leaveOut(g.lastSeq+1, end, uint16(end-g.lastSeq))
	// the counts as they would stand at the frame's last unit, for what is measured against it
	m, rest := h.lay.mark, h.lay.mark.Count-1-h.lay.mark.Index
	middle := m.Class() == capMid
	if middle {
		m.L1 += rest
		g.skipUpper = true
	}
	m.Index = m.Count - 1
	last := h.lay
	last.mark = m
	g.lastSeq, g.last = end, last

	d.mu.Lock()
	if d.forgotten[k.streamID] {
		d.mu.Unlock()
		return
	}
	s := d.streamLocked(k.streamID)
	if middle {
		s.CutMiddle++
	} else {
		s.CutTop++
	}
	mid, top := s.CutMiddle, s.CutTop
	d.mu.Unlock()
	d.lim.Log(d.log, slog.LevelInfo, "cut:"+k.streamID, "Left frames of an upper layer out of the picture whole",
		"stream", k.streamID, "broadcaster", calllog.Peer(k.broadcaster), "middle_total", mid, "top_total", top)
}

// leaveOut notes units that will not be given: late copies are dropped, and the n numbers they
// would have had close up for every unit after them, one that comes late to fill an earlier hole
// among them.
func (g *wholeGate) leaveOut(from, to uint32, n uint16) {
	g.shifts = append(g.shifts, shiftMark{to + 1, g.shift})
	if len(g.shifts) > maxGoneKept {
		g.forgot, g.floor = true, g.shifts[0].from
		g.shifts = g.shifts[1:]
	}
	g.shift += n
	g.gone = append(g.gone, unitRange{from, to})
	if len(g.gone) > maxGoneKept {
		g.gone = g.gone[1:]
	}
}

func (g *wholeGate) isGone(seq uint32) bool {
	for _, r := range g.gone {
		if int32(seq-r.from) >= 0 && int32(seq-r.to) <= 0 {
			return true
		}
	}
	return false
}

func (g *wholeGate) shiftFor(seq uint32) uint16 {
	for _, m := range g.shifts {
		if int32(seq-m.from) < 0 {
			return m.before
		}
	}
	return g.shift
}

// give numbers a unit and hands it to the consumer; g.mu must be held.
func (d *MediaDispatcher) give(g *wholeGate, k sourceKey, h heldUnit, shift uint16) {
	if g.dead.Load() {
		return
	}
	unit := h.p
	d.mu.Lock()
	ok := d.renumberLocked(k, unit.Seq, h.lay, unit.Payload)
	d.mu.Unlock()
	if !ok {
		return
	}
	if shift != 0 && len(unit.Payload) >= 12 {
		binary.BigEndian.PutUint16(unit.Payload[2:4], binary.BigEndian.Uint16(unit.Payload[2:4])-shift)
	}
	d.consumer.OnLocalVideo(&unit)
}

// arm has the gate looked at again at due; g.mu must be held.
func (d *MediaDispatcher) arm(g *wholeGate, k sourceKey, due time.Time) {
	if w := g.ref.wake; !w.IsZero() && (due.IsZero() || w.Before(due)) {
		due = w
	}
	if due.IsZero() || g.due.Equal(due) {
		return
	}
	if g.timer != nil {
		g.timer.Stop()
	}
	g.due = due
	g.timer = time.AfterFunc(time.Until(due), func() {
		select {
		case <-d.stop:
			return
		default:
		}
		g.mu.Lock()
		defer g.mu.Unlock()
		if g.dead.Load() {
			return
		}
		g.due = time.Time{}
		d.advance(g, k)
	})
}
