package call

import (
	"log/slog"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// The browser encoder only learns about the loopback to the bridge, which never congests. This
// loop watches the real path (outbox drops and queue depth) and caps the encoder with REMB (an
// encoder outside the webview, through SetLocalEncoder): a little when the path starts to back
// up, more when it is full, by half when the queue overflowed, then it waits for the cut to show
// before cutting again, and climbs back only after the path has stayed clean for a while, never
// above the preset. A jumpy rate makes a jumpy picture: each cut costs the encoder frames or
// detail, so a single late frame is not worth one.
//
// The path beyond the queue is the viewers' to see: their reports (feedback.go) count like the
// queue's own state, the worst of them and the queue's together; a viewer found weak counts only
// when no other viewer reports. A viewer that loses a tenth of
// the stream or waits on a long queue also caps the rate at nine tenths of what reaches it, the
// rate its path carries: cutting by quarters from 12 Mbit/s took seconds to find a 4 Mbit/s
// link, each of them costing the viewer frames. A little loss or queueing holds the rate where
// it is.
//
// It remembers the rate a trouble began at and climbs back to it slowly: climbing at full speed
// took a 120 fps stream from 7 back to 20 Mbit/s in ten seconds, straight into the next overflow
// of a link that carried 15, and every overflow cost the viewer hundreds of packets and a
// keyframe. The rate is forgotten after a while clean, as links get better too.
//
// Most of the viewers followed with paths that queue at what arrives (a hold or worse with the
// delay well above its lowest), or heavy twice in a row, tell what the path carries (feedback.go
// quorum): the most that arrived in the last ticks, counted as the encoder's video (media.VideoShareFor: the headers, the seal
// and the signature travel too, and the parity in the same proportion). The rate goes to nine
// tenths of that at once and climbs no higher while the figure is fresh: a rate that probed at
// the path's capacity parked on a full queue, lost a keyframe to it, and a 4K60 stream froze
// (STREAM-LOAD-2-final). Then it probes past it two percent a tick, past it too (left behind at
// 1.1 x, six percent a tick ran a 4K60 stream into its link before a report could tell), and
// forgets it after a while clean, as the rate the last trouble began at.
const (
	rateInterval   = 500 * time.Millisecond
	rateCutMild    = 0.9  // a few drops, or a queue filling up
	rateCutHeavy   = 0.75 // many drops, or a queue half full
	rateCutFlood   = 0.5  // the queue overflowed: the link carries much less than we send
	rateClimb      = 1.06
	rateProbe      = 1.02 // the climb near the rate the last trouble began at
	rateNearCeil   = 0.85 // from this share of that rate on, the climb is rateProbe
	ratePastCeil   = 1.1  // ... up to this share, past which the rate is forgotten: the link carries more now
	rateCeilingTTL = 60   // clean ticks after which that rate is forgotten
	rateCooldown   = 2    // ticks after a cut before the next one
	rateCleanRun   = 4    // clean ticks before climbing back
	rateFloorKbps  = 600
	rateObserved   = 0.9  // of what a full path carried
	rateCarriedTTL = 20   // clean ticks the climb waits below that before it probes past it
	rateCarriedOf  = 4    // rate ticks over which the most that arrived is what the path carries
	rateBurstTimes = 3    // an encoder output this many times the least of the ticks before is a burst
	rateStarvedBy  = 3    // a viewer getting less than this share of what is sent, two ticks running, is starved
	rateSteady     = 0.8  // two ticks' arrivals this close are a line's rate, not a backlog
	rateQueueSlow  = 1000 // ms: a delay over it and growing is a narrow line
	rateBurstMin   = 1500 // kbit/s: below it a jump is not one
	rateFullMs     = 40   // a viewer's queue this long above its lowest delay: its path is full
	heavyDrops     = 8    // new drops in one tick that make it heavy
	floodDrops     = 100  // ... and that mean the queue overflowed
	// rateFilled: an encoder that produced less than this share of the rate lately does not fill it
	// (a still screen). What arrived then tells what was sent, not what the path carries.
	rateFilled = 0.7
	// Far below the rate the cuts began at, a clean path is climbed fast (rateRecover a tick, up
	// to rateRecoverBelow of it): what is that far under is where cuts left the rate, not what the
	// link was found to carry. Where no cut took the rate down, the climb is as ever.
	rateRecover      = 1.25
	rateRecoverBelow = 0.7
	// The age of the oldest packet waiting in our own send queue grades the path long before it drops.
	rateQueueHold  = 50 * time.Millisecond
	rateQueueMild  = 150 * time.Millisecond
	rateQueueHeavy = 400 * time.Millisecond
	// A viewer's delay that grows two ticks running by this much a tick, above rateFullMs, holds the climb: the
	// queue is filling before the grade says so (the delay's slope, as congestion control reads it).
	rateSlopeMs = 15
	// A stall is a queue of seconds that then goes: a viewer's delay of rateStallMs with next to no loss. It leaves the
	// rate far below what ran before it (under rateStalled of it); once the delay is gone and the path clean, the rate
	// is probed back, rateJump a tick, past the figures the stall left. A narrow link does not look so (a policer
	// loses, a shallow shaper queues less), and a probe that meets trouble (delay, loss, a grade) goes back at once to
	// the rate that held before it, ends, and waits for another stall, twice as long.
	rateStallMs    = 1000
	rateStallLoss  = 0.02
	rateStalled    = 0.5
	rateProbeAfter = 1
	rateJump       = 2.0
	rateJumpFirst  = 0.25 // a probe's first step reaches at least this share of the rate before
	rateJumpTo     = 0.8  // from this share of the rate before on, the way up is rateRecover a tick
)

// sendRateState is the send rate control's memory, per room: the rate now, and what it needs to cut
// and climb with sense (see next).
type sendRateState struct {
	kbps        float64
	lastDropped uint64
	at          time.Time
	sinceCut    int     // ticks since the last cut
	clean       int     // clean ticks in a row
	ceiling     float64 // the rate the last trouble began at; 0: none known
	carried     float64 // the encoder rate a full path carried lately; 0: none known
	from        float64 // the highest rate cuts began at lately, to be won back; 0: none
	// what the encoder produced: its count at the tick before and kbit/s in the last ticks
	// (outputs of them noted); limited: it does not fill the rate
	offeredBytes uint64
	offered      [rateCarriedOf + 1]float64
	outputs      int
	limited      bool
	burst        int       // ticks left in which a jump of the encoder's output hides the path
	starved      int       // ticks running a viewer got under a third of what was sent
	viewerKbps   int       // what the viewer counted arriving, a tick ago
	viewerDelay  int       // the viewer's delay, ms, a tick ago
	noBurst      bool      // a test's seam: the rate control as it was before the burst rule
	output       float64   // what the encoder produced in the last tick, kbit/s
	settleUntil  time.Time // until then a changed path's reports cut nothing
	fast         bool      // the last step climbed fast
	// the probe back after a stall: how many clean ticks the next one waits (0: rateProbeAfter), whether one
	// is under way, and the ticks left in which a cut counts as its failure
	probeWait int
	probing   bool
	probeFrom float64 // the rate that held before the probe's last step
	stalled   bool    // a stall was seen and not yet probed back from
	rising    int     // ticks running the viewer's delay grew
	// the last decision, for the statistics (streamdiag.go)
	state, cutReason string
	grade            congestion
}

// noteOffered takes the encoder's count at a tick, since after the one before, and returns the most
// it produced in a tick lately, kbit/s; false while there is too little to go by (a count that
// never moved is no count).
func (r *sendRateState) noteOffered(bytes uint64, since time.Duration) (float64, bool) {
	prev := r.offeredBytes
	r.offeredBytes = bytes
	if prev == 0 || bytes < prev || since <= 0 || since > 4*rateInterval {
		r.outputs = 0
		return 0, false
	}
	r.output = float64(bytes-prev) * 8 / 1000 / since.Seconds()
	// a jump: the encoder did not fill the rate (a still screen) and now fills it and more; a rate
	// that climbs under an encoder that follows it is no burst
	jump := r.limited && r.outputs >= 1 && r.output >= rateBurstMin && r.output >= rateBurstTimes*minOf(r.offered[:min(r.outputs, len(r.offered))])
	r.offered[r.outputs%len(r.offered)] = r.output
	r.outputs++
	if jump && !r.noBurst {
		r.burst = rateCarriedOf + 1
	}
	most := 0.0
	for _, v := range r.offered[:min(r.outputs, len(r.offered))] {
		most = max(most, v)
	}
	return most, r.outputs >= rateCarriedOf
}

// congestion is how backed up the path is in one tick: the viewers' grades and the queue's are
// the same scale.
type congestion = media.Congestion

const (
	pathClean = media.PathClean
	pathHold  = media.PathHold
	pathMild  = media.PathMild
	pathHeavy = media.PathHeavy
	pathFlood = media.PathFlood
)

// rateTickLocked runs the rate control once per rateInterval: it grades the path (our own queue and
// the viewers' reports), takes one step of the rate (next) and hands the result to each stream's
// encoder: the desktop's own encoder through SetBitrate, the browser's through REMB. m.mu must be held.
func (m *CallManager) rateTickLocked(room *ActiveRoomState, now time.Time) {
	r := &room.sendRate
	if now.Sub(r.at) < rateInterval {
		return
	}
	since := now.Sub(r.at)
	r.at = now
	m.oneViewerLocked(room, now)
	br := room.Bridge
	if br == nil || room.Dispatcher == nil || len(room.localStreams) == 0 {
		r.kbps = 0
		r.offeredBytes, r.outputs = 0, 0
		return
	}
	capKbps := 0
	for _, ann := range room.localStreams {
		capKbps += ann.BitrateKbps
	}
	if capKbps <= 0 {
		return
	}

	dropped, backlog := room.videoPressure()
	newDrops := dropped - r.lastDropped
	r.lastDropped = dropped
	level := pathClean
	switch {
	case newDrops >= floodDrops:
		level = pathFlood
	case newDrops >= heavyDrops || backlog > media.VideoQueueLen/2:
		level = pathHeavy
	case newDrops > 0 || backlog > media.VideoQueueLen/4:
		level = pathMild
	}
	switch delay := room.videoQueueDelay(m.selfID); {
	case delay >= rateQueueHeavy:
		level = max(level, pathHeavy)
	case delay >= rateQueueMild:
		level = max(level, pathMild)
	case delay >= rateQueueHold:
		level = max(level, pathHold)
	}
	queue := level
	viewer, weak, full := m.viewersLocked(room, now)
	if viewer.viewer == (types.PeerID{}) && !m.otherViewerLocked(room, weak.viewer, now) {
		viewer = weak // the weak viewer is the one viewer: the stream is theirs to follow
		full.strong = full.weak
	}
	// A viewer's flood (a stall of a moment, its backlog arriving at once) is a heavy cut with the
	// cooldown; only the own queue overflowing skips the cooldown, or one hiccup halves the rate twice.
	level = max(level, min(viewer.fb.Level, pathHeavy))
	floor := float64(rateFloorKbps * len(room.localStreams))
	carried := 0.0
	if full.strong > 0 {
		share := 1.0
		for id := range room.localStreams {
			share = min(share, room.Dispatcher.VideoShare(id))
		}
		carried = share * float64(full.strong)
	}
	sent, known := r.noteOffered(room.offeredBytes(), since)
	r.limited = known && r.kbps > 0 && sent < rateFilled*r.kbps
	if r.limited && !(carried > 0 && carried < rateFilled*sent) {
		// the path delivers what it is sent: the figure is the encoder's, not the path's; and with
		// no queue anywhere, a little trouble is no reason to lower a rate that is not used
		carried = 0
		if queue == pathClean && level == pathMild && viewer.fb.DelayMs < rateFullMs {
			level = pathHold
		}
	}
	// A viewer that gets under a third of what is sent is on a narrow line, or the burst is
	// still arriving: a burst is no excuse to hold the rate when it is that, so the usual cut
	// applies at that tick; when what arrives is also steady it is the line, and what arrived is
	// what it carries (REG-BURST-1b)
	starved, slow, steady := false, false, false
	if r.output > 0 && viewer.viewer != (types.PeerID{}) {
		share := 1.0
		for id := range room.localStreams {
			share = min(share, room.Dispatcher.VideoShare(id))
		}
		starved = share*float64(viewer.fb.Kbps) < r.output/rateStarvedBy
		if starved {
			r.starved++
		} else {
			r.starved = 0
		}
		slow = viewer.fb.DelayMs > rateQueueSlow && viewer.fb.DelayMs > r.viewerDelay
		// a bottleneck delivers about the same each tick; the backlog of a burst does not
		cur, was := float64(viewer.fb.Kbps), float64(r.viewerKbps)
		steady = was > 0 && min(cur, was) >= rateSteady*max(cur, was)
		if viewer.fb.DelayMs >= rateFullMs && viewer.fb.DelayMs >= r.viewerDelay+rateSlopeMs {
			r.rising++
		} else {
			r.rising = 0
		}
		if r.rising >= 2 {
			level = max(level, pathHold)
		}
		if viewer.fb.DelayMs >= rateStallMs && viewer.fb.Loss < rateStallLoss {
			r.stalled = true
		}
		if r.probing && (viewer.fb.DelayMs >= rateFullMs || viewer.fb.Loss >= rateStallLoss) {
			level = max(level, pathMild)
		}
		r.viewerDelay, r.viewerKbps = viewer.fb.DelayMs, viewer.fb.Kbps
	}
	if r.burst > 0 {
		// the encoder jumped lately: what the viewer reports is the burst's own backlog, not what
		// the path carries; only the own queue cuts until it has cleared
		r.burst--
		if !(starved || slow) || !steady {
			carried = 0
		}
		if queue < pathMild && !starved && !slow {
			level = min(level, pathHold)
		}
	}
	if now.Before(r.settleUntil) { // a path just changed (pathChangedLocked)
		carried = 0
		if queue < pathMild {
			level = min(level, pathHold)
		}
	}
	before := r.kbps
	// the preset less what parity above fecRateParity takes of it
	was := m.fecRoomLocked(room)
	r.kbps = r.step(was.cap, min(floor, was.cap), level, carried)
	m.noteDecisionLocked(r, rateDecision{from: before, to: r.kbps, carried: carried, own: queue, level: level, viewer: viewer})
	m.fecTickLocked(room, queue, now)
	set := m.fecRoomLocked(room)
	r.reparity(was, set, floor)
	if queue >= pathMild {
		m.debugOnce("congested", "Upload path congested, lowering the send bitrate",
			"kbps", int(r.kbps), "cap_kbps", capKbps, "new_drops", newDrops, "backlog", backlog)
	}
	if viewer.fb.Level >= pathMild {
		m.lim.Log(m.logger, slog.LevelInfo, "viewer-congested", "A viewer's path is congested, lowering the send bitrate",
			"kbps", int(r.kbps), "viewer", calllog.Peer(viewer.viewer), "level", int(viewer.fb.Level),
			"loss", int(viewer.fb.Loss*1000)/10.0, "delay_ms", viewer.fb.DelayMs, "viewer_kbps", viewer.fb.Kbps)
	}

	type limit struct {
		role string
		bps  uint64
		enc  LocalEncoder
		hz   []int // the viewers' screens, for an encoder that follows them
	}
	var limits []limit
	for id, ann := range room.localStreams {
		share := r.kbps * float64(ann.BitrateKbps) * room.fec[id].factor() / set.weight
		share = min(share, float64(ann.BitrateKbps))
		role := captureRole(ann.MediaType)
		l := limit{role, uint64(share * 1000), m.encoders[role], nil}
		if _, ok := l.enc.(ViewerScreens); ok {
			if sm, ok := room.StreamEngine.GetStreamManifest(id); ok {
				for _, sub := range sm.Subscribers {
					l.hz = append(l.hz, min(max(sm.Profiles[sub].DisplayHz, 0), tree.MaxDisplayHz))
				}
			}
		}
		limits = append(limits, l)
	}
	m.later(func() {
		for _, l := range limits {
			if l.enc != nil {
				l.enc.SetBitrate(l.bps)
				if v, ok := l.enc.(ViewerScreens); ok {
					v.SetViewerRates(l.hz)
				}
				continue
			}
			_ = br.SetSendBitrate(l.role, l.bps) // the bridge logs failures, rate limited
		}
	})
}

// next is one step of the rate knowing nothing of what the path carries.
func (r *sendRateState) next(capKbps, floor float64, level congestion) float64 {
	return r.step(capKbps, floor, level, 0)
}

// step is one step of the rate; zero means no rate yet, which starts at the preset. carried, when
// not 0, is the encoder rate a full path carried this tick: the rate goes below it and climbs no
// higher for a while (see the constants).
func (r *sendRateState) step(capKbps, floor float64, level congestion, carried float64) float64 {
	kbps := r.kbps
	calm := r.clean // clean ticks before this one
	r.sinceCut++
	r.fast = false
	if level == pathClean { // a hold keeps the rate: no climb, no cut
		r.clean++
	} else {
		r.clean = 0
	}
	if r.clean >= rateCeilingTTL { // as links get better too
		r.ceiling, r.carried, r.from, r.probeWait = 0, 0, 0, 0
	}
	if r.probing && level >= pathMild { // the probe ran into the line: back to what held, and no more of it
		r.endProbe(true)
		r.sinceCut, r.clean = 0, 0
		return min(max(r.probeFrom, floor), capKbps)
	}
	if r.probing && kbps >= 0.95*capKbps {
		r.endProbe(false)
	}
	if carried > 0 {
		r.carried = carried
	}
	switch {
	case kbps == 0:
		kbps = capKbps
	case level >= pathMild && (r.sinceCut > rateCooldown || level == pathFlood):
		// the first cut of a trouble marks the rate the link could not carry; the cuts that follow
		// it within the same trouble do not lower that mark to wherever the trouble ended
		// A rate the encoder did not fill was not tried: it marks nothing.
		if !r.limited && (r.ceiling == 0 || calm >= rateCleanRun) {
			r.ceiling, r.from = kbps, kbps
		}
		r.from = max(r.from, kbps)
		cut := rateCutMild
		switch level {
		case pathHeavy:
			cut = rateCutHeavy
		case pathFlood:
			cut = rateCutFlood
		}
		kbps *= cut
		r.sinceCut = 0
	case level == pathClean && carried == 0 && (r.probing || r.stalled && kbps < r.from*rateStalled) && r.clean >= max(r.probeWait, rateProbeAfter):
		// probe back: what the stall left (the figure of a path then full, the rate it began at) is old news
		r.probing, r.fast, r.probeFrom = true, true, kbps
		r.ceiling, r.carried = 0, 0
		climb := rateJump
		if kbps >= capKbps*rateJumpTo {
			climb = rateRecover
		}
		kbps = min(max(kbps*climb, r.from*rateJumpFirst), capKbps)
	case level == pathClean && (r.clean >= rateCleanRun || r.clean >= 1 && r.from > 0 && kbps < r.from*rateNearCeil):
		if r.ceiling > 0 && kbps > r.ceiling*ratePastCeil {
			r.ceiling = 0
		}
		climb := rateClimb
		switch {
		case r.ceiling > 0 && kbps >= r.ceiling*rateNearCeil:
			climb = rateProbe
		case kbps < r.from*rateRecoverBelow:
			climb = min(rateRecover, max(rateClimb, r.from*rateRecoverBelow/kbps))
			r.fast = true
		}
		// below the figure of a full path the climb is as ever, up to nine tenths of it; there it
		// waits, then probes two percent a tick until the figure is forgotten (rateCeilingTTL)
		top := rateObserved * r.carried
		switch {
		case r.carried == 0 || top <= floor: // a figure the rate cannot go below holds nothing
			kbps *= climb
		case kbps < top:
			kbps = min(kbps*climb, top)
		case r.clean >= rateCarriedTTL:
			kbps *= rateProbe
		}
	}
	if carried > 0 {
		kbps = min(kbps, rateObserved*carried)
	}
	return min(max(kbps, floor), capKbps)
}

// endProbe ends a probe back after a stall; a failed one makes the next wait twice as long.
func (r *sendRateState) endProbe(failed bool) {
	r.probing, r.stalled = false, false
	if failed {
		r.probeWait = min(2*max(r.probeWait, rateProbeAfter), rateCeilingTTL)
	}
}

// minOf is the least of v (0 when empty).
func minOf(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	return slices.Min(v)
}
