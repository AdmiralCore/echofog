package media

import (
	"math"
	"sync"
	"time"

	"github.com/echofog/echofog-core/pkg/videolayer"
)

// What a viewer tells the broadcaster about its path. The broadcaster's own rate control only sees
// its send queue; a link that drops or delays packets further on (a laptop's Wi-Fi, a provider)
// went unnoticed, the broadcaster kept sending what the link could not carry, and every burst of
// loss cost the viewer a keyframe, which made the next burst worse. So each viewer measures, every
// FeedbackInterval, the share of a stream's units that did not come the first time (it had to ask
// for them again), how far the fragments queue up on the way, and how much arrives; the call layer
// sends the worst of its subtree up the stream's tree.
//
// The delay needs no clock in common: every fragment carries the time its unit was sealed at the
// broadcaster, so arrival minus that time is the path's delay plus a constant offset between the
// clocks. Its lowest value over the last seconds stands for the empty path; how far the fragments
// of a moment are above it is the queue.

// FeedbackInterval is how often a viewer measures and reports.
const FeedbackInterval = 250 * time.Millisecond

const (
	feedbackBaseline = 40 // windows the lowest delay is kept over: 10 s
	feedbackMinUnits = 30 // fewer units in two windows say nothing about loss
	// feedbackLateMs: a fragment sealed this long before the newest one is a resend (it comes a
	// NACK's wait and a round trip later), not a first arrival
	feedbackLateMs = 25
	// feedbackJump: a stream that moves this far at once restarted, or we joined it late
	feedbackJump = 4096
)

// Congestion is how loaded a viewer's path is, from free to overflowing; the broadcaster's rate
// control treats it like the state of its own send queue.
type Congestion uint8

const (
	PathClean Congestion = iota // the rate may climb
	PathHold                    // some loss or queueing: the rate stays
	PathMild                    // the path is filling up: the rate goes down a little
	PathHeavy                   // the path cannot carry the rate
	PathFlood                   // much of the stream is lost
)

// Feedback is one window of a viewer's measurement of a stream.
type Feedback struct {
	Level   Congestion
	Kbps    int     // what arrived the first time, the rate the path carried
	Loss    float64 // the share of units that had to be asked for
	DelayMs int     // the queue: how far the window's delay is above the path's lowest
	// FirstLoss is the share of units that did not come the first time: rebuilt from parity or asked for again,
	// each once. It is what the parity share is chosen by: Loss alone falls as parity repairs more.
	FirstLoss float64
}

// A loss the NACKs and the parity repair, with no queue building, is the path's random loss, not
// its limit. A stream that held and cut itself at 2 % found no way back up: that grade was "hold",
// which never climbs, and the noise of a few hundred units a window cut it again (STREAM-INV-4).
// But the noise is a matter of how many units a window holds: ~100 at 600 kbit/s, thousands at
// 25 Mbit/s. A fixed 4 % / 8 % let eight viewers of a 2K144 stream lose 2-9 % at 25-38 Mbit/s with
// no queue, climb or hold there and resend five times as much (STREAM-FIX-7c). So both bands are
// the old ones (hold 2 %, mild 5 %) plus a margin of standard deviations of the loss measured
// over the units of the two windows, capped at what STREAM-FIX-7 had (hold 4 %, mild 8 %; mild
// stays below heavy): at a hundred units that is 4 % / 8 %, at three thousand 2.4 % / 5.6 %. The
// hold margin is wide (2.5): the climb needs four clean ticks in a row, and one at 1.4 pinned a
// 3 % path at a third of its rate.
const (
	holdLoss  = 0.02
	mildLoss  = 0.05
	holdNoise = 2.5
	mildNoise = 1.4
	holdMax   = 0.04 // the rate stays
	mildMax   = 0.08 // the rate goes down a little
	// heavyLost: a share grades a window heavy or worse only with this many units lost behind it:
	// at a few hundred kbit/s two windows hold some tens, and three late ones are ten percent
	heavyLost = 8
)

// band is the loss from which a window counts as `base` or worse, given the units it holds.
func band(base, noise, ceiling, units float64) float64 {
	n := max(units, feedbackMinUnits)
	return min(ceiling, base+noise*math.Sqrt(base*(1-base)/n))
}

// congestionOf grades a window by the loss of the last two (one window of a quarter second is
// a few hundred units, too few to tell 10% from 15%) and a burst in the last one alone. Delay
// must last two windows, as one large frame (a keyframe) fills the path for a moment on its own.
func congestionOf(loss, burst, units float64, lossKnown bool, q, prevQ int) Congestion {
	both := func(ms int) bool { return q >= ms && prevQ >= ms }
	enough := lossKnown && math.Round(loss*units) >= heavyLost
	switch {
	case enough && (loss >= 0.25 || burst >= 0.30), both(500):
		return PathFlood
	case enough && loss >= 0.10, both(200):
		return PathHeavy
	case lossKnown && loss >= band(mildLoss, mildNoise, mildMax, units), q >= 80 && prevQ >= 40 && q > prevQ, both(120):
		return PathMild
	case lossKnown && loss >= band(holdLoss, holdNoise, holdMax, units), q >= 40:
		return PathHold
	}
	return PathClean
}

// rxMeter measures one watched stream. Loss is what this node had to ask its parent for: a unit
// still missing when the reorder wait of the first NACK ran out (nackGap), against the units the
// stream moved on by; packets that only came out of order are not lost. A resend carries the time
// its unit was first sealed, far behind the newest: it is left out of the delay and the rate.
type rxMeter struct {
	started   bool
	highest   uint32  // the newest unit seen
	newestTs  uint32  // the newest sealing time seen
	units     float64 // units the stream moved on by in this window
	lost      float64 // ... that had to be asked for
	fixed     float64 // ... and that parity rebuilt before anybody asked
	prevFixed float64
	prevUnits float64 // the same for the window before
	prevLost  float64
	bytes     int
	delaySum  int64
	delayN    int
	delayMin  int64
	baselines [feedbackBaseline]int64 // the lowest delay of each recent window
	nBase     int
	prevQ     int
	settle    int   // windows left that follow a change of path (newPath)
	space     uint8 // what seq counts: unit seqs (capAll), or the packets of the layers up to it
}

// newRxMeter makes a meter that has seen nothing yet.
func newRxMeter() *rxMeter { return &rxMeter{space: capAll} }

// add takes a fragment that arrived at now (ms on this node's clock).
func (r *rxMeter) add(seq uint32, ts uint32, size int, now int64) {
	if jump := int32(seq - r.highest); !r.started || jump > feedbackJump || jump < -feedbackJump {
		// the first fragment, or the stream jumped: count from here on, keep the path's delay
		r.started, r.highest, r.newestTs = true, seq, ts
		r.units, r.lost, r.prevUnits, r.prevLost = 0, 0, 0, 0
		r.fixed, r.prevFixed = 0, 0
	}
	if jump := int32(seq - r.highest); jump > 0 {
		r.units += float64(jump)
		r.highest = seq
	}
	if int32(ts-r.newestTs) > 0 {
		r.newestTs = ts
	}
	if int32(r.newestTs-ts) > feedbackLateMs {
		return // a resend
	}
	r.bytes += size
	d := int64(int32(uint32(now) - ts)) // arrival minus sealing, both in ms; wraps every 49 days
	if r.delayN == 0 || d < r.delayMin {
		r.delayMin = d
	}
	r.delaySum += d
	r.delayN++
}

// window closes the measurement of the last interval.
func (r *rxMeter) window(interval time.Duration) Feedback {
	var fb Feedback
	if !r.started {
		return fb
	}
	fb.Kbps = int(int64(r.bytes) * 8 / max(interval.Milliseconds(), 1))
	if r.settle > 0 {
		r.settle--
		r.units, r.lost, r.prevUnits, r.prevLost = 0, 0, 0, 0
		r.fixed, r.prevFixed = 0, 0
		r.bytes, r.delaySum, r.delayN = 0, 0, 0
		return fb
	}
	units, lost := r.units+r.prevUnits, r.lost+r.prevLost
	lossKnown := units >= feedbackMinUnits
	burst := 0.0
	if units > 0 {
		fb.Loss = min(1, lost/units)
		fb.FirstLoss = min(1, (lost+r.fixed+r.prevFixed)/units)
	}
	if r.units >= feedbackMinUnits {
		burst = min(1, r.lost/r.units)
	}
	if r.delayN > 0 {
		r.baselines[r.nBase%feedbackBaseline] = r.delayMin
		r.nBase++
		base := r.baselines[0]
		for i := 1; i < min(r.nBase, feedbackBaseline); i++ {
			base = min(base, r.baselines[i])
		}
		fb.DelayMs = int(max(0, r.delaySum/int64(r.delayN)-base))
	}
	fb.Level = congestionOf(fb.Loss, burst, units, lossKnown, fb.DelayMs, r.prevQ)
	r.prevQ = fb.DelayMs
	if r.units >= feedbackMinUnits/2 {
		r.prevUnits, r.prevLost, r.prevFixed = r.units, r.lost, r.fixed
		r.units, r.lost, r.fixed = 0, 0, 0
	}
	r.bytes, r.delaySum, r.delayN = 0, 0, 0
	return fb
}

// rxMeters keeps a meter per watched stream.
type rxMeters struct {
	mu     sync.Mutex
	meters map[string]*rxMeter
	// changes counts the changes of path told for each stream
	changes map[string]int
}

// add takes a fragment of a watched stream. A stream whose layers are cut on the way here is
// counted in the numbering of the layers it gets (space, pos: see unitLayer.space), so the frames
// left out for us do not pass for units that came.
func (m *rxMeters) add(p *MediaPacket, size int, now time.Time, space uint8, pos uint16) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.meters == nil {
		m.meters = make(map[string]*rxMeter)
	}
	r := m.meters[p.StreamID]
	if r == nil {
		r = newRxMeter()
		m.meters[p.StreamID] = r
	}
	seq := p.Seq
	if space != r.space {
		if r.started {
			// another numbering from here on: start it where we are, keep the windows
			at := seq
			if space != capAll {
				at = uint32(pos)
			}
			r.highest = at - 1
		}
		r.space = space
	}
	if space != capAll {
		seq = r.highest + uint32(int32(int16(pos-uint16(r.highest))))
	}
	r.add(seq, p.Timestamp, size, now.UnixMilli())
}

// lost counts units of a stream this node asks its parent for the first time.
func (m *rxMeters) lost(streamID string, units int) {
	m.mu.Lock()
	if r := m.meters[streamID]; r != nil {
		r.lost += float64(units)
	}
	m.mu.Unlock()
}

// repaired counts units of a stream that parity rebuilt before they were asked for.
func (m *rxMeters) repaired(streamID string, units int) {
	m.mu.Lock()
	if r := m.meters[streamID]; r != nil {
		r.fixed += float64(units)
	}
	m.mu.Unlock()
}

// drop forgets a stream's meter (it is not watched any more).
func (m *rxMeters) drop(streamID string) {
	m.mu.Lock()
	delete(m.meters, streamID)
	m.mu.Unlock()
}

// StreamFeedback closes the window of every watched stream that sent something since it started
// and returns what the path did; the call layer calls it every FeedbackInterval.
func (d *MediaDispatcher) StreamFeedback(interval time.Duration) map[string]Feedback {
	d.rx.mu.Lock()
	defer d.rx.mu.Unlock()
	out := make(map[string]Feedback, len(d.rx.meters))
	for id, r := range d.rx.meters {
		if r.started {
			out[id] = r.window(interval)
		}
	}
	return out
}

// CongestionOf grades a window by loss and queue delay as a viewer's report does (loss and burst
// are shares, q and prevQ the delay above the path's lowest, in ms, this window and the last).
// Exported for the call layer's tests of the rate control.
func CongestionOf(loss, burst, units float64, lossKnown bool, q, prevQ int) Congestion {
	return congestionOf(loss, burst, units, lossKnown, q, prevQ)
}

// rtpVideoHeader is what a capture's RTP packet carries besides the encoder's video: the RTP
// header, the layer mark and the FU-A indicator and header.
const rtpVideoHeader = 12 + videolayer.ExtensionLen + 2

// VideoShareFor is the share of a full video fragment's bytes, as a viewer counts what arrived
// (Feedback.Kbps), that is the encoder's own video, for a stream ID this long on a transport with
// this datagram floor (0: none): a unit is one RTP packet of VideoUnitBudgetFor bytes, sealed with
// the header, nonce and tag and signed. The rate control sets the encoder's bits; the path carries
// all of them, so what arrived times this share is the encoder rate the path carried. The parity
// is not counted in what arrived, and it goes in the same proportion to the video either way.
func VideoShareFor(streamIDLen, floor int) float64 {
	unit := VideoUnitBudgetFor(streamIDLen, floor)
	return float64(unit-rtpVideoHeader) / float64(unit+UnitSigLen+SealOverhead(streamIDLen))
}

// VideoShare is VideoShareFor a stream on the paths this node sends on now.
func (d *MediaDispatcher) VideoShare(streamID string) float64 {
	return VideoShareFor(len(streamID), d.datagramFloor())
}

// pathSettleWindows are the windows after a change of path that measure nothing but what arrives:
// packets still on their way along the old path come after, or before, the new path's own, and are
// overtaken or read as a delay the new path does not have.
const pathSettleWindows = 2

// newPath tells the meter that the stream now comes along another path: the lowest delay and the
// loss of the old one say nothing of it.
func (r *rxMeter) newPath() {
	r.nBase, r.prevQ, r.settle = 0, 0, pathSettleWindows
	r.units, r.lost, r.prevUnits, r.prevLost = 0, 0, 0, 0
	r.fixed, r.prevFixed = 0, 0
	r.delaySum, r.delayN = 0, 0
}

// PathChanged tells that the path a watched stream comes along is another one now.
func (d *MediaDispatcher) PathChanged(streamID string) {
	d.rx.mu.Lock()
	defer d.rx.mu.Unlock()
	if d.rx.changes == nil {
		d.rx.changes = make(map[string]int)
	}
	d.rx.changes[streamID]++
	if r := d.rx.meters[streamID]; r != nil {
		r.newPath()
	}
}

// PathChanges is how often the path a watched stream comes along changed.
func (d *MediaDispatcher) PathChanges(streamID string) int {
	d.rx.mu.Lock()
	defer d.rx.mu.Unlock()
	return d.rx.changes[streamID]
}

// SetParityShare sets the parity a local stream goes out with, a share of its fragments; until it is set, rsShare.
func (d *MediaDispatcher) SetParityShare(streamID string, share float64) {
	d.fecTx.setShare(streamID, share)
}

// ParityShare is the share of parity a local stream goes out with.
func (d *MediaDispatcher) ParityShare(streamID string) float64 {
	return d.fecTx.share(streamID, rsShare)
}
