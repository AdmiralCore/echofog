package call

import (
	"math"
	"slices"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// What the regulator of a stream's rate does, for the stream's statistics and its log
// (STREAM-METRICS-1a).

// RegulatorDiag is the rate control of this node's streams as it is now.
type RegulatorDiag struct {
	TargetKbps  int    // what the encoders may send, all streams together
	PresetKbps  int    // what their presets ask for
	CarriedKbps int    // what a full path was found to carry lately; 0: none known
	Step        int    // the grade of the last rate tick: media.Congestion, 0 clean to 4 flood
	State       string // probe, hold, backoff or recover
	// CutReason says why the rate was cut since the statistics were last read, empty when it was
	// not: queue (this node's send queue), loss or delay (a viewer's report), carried (held below
	// what a full path carried).
	CutReason  string
	AppLimited bool // the encoder does not fill the rate
	EncOutKbps int  // what the encoders produced in the last rate tick
	Viewers    int  // viewers whose report on a stream of this node is fresh
}

// Why a key picture is asked of the node's own encoder.
const (
	keyframeForViewer = "viewer" // a viewer asked for it
	keyframeForRewind = "rewind" // the periodic one that feeds a viewer's rewind buffer
	keyframeForUser   = "user"   // the window asked, its decoder is stuck (FREEZE-PLI-1)
)

// regulatorDiagLocked is the rate control now (nil: the node streams nothing). It takes the reason
// of the cuts told so far. m.mu must be held for writing.
func (m *CallManager) regulatorDiagLocked(room *ActiveRoomState) *RegulatorDiag {
	if room == nil || len(room.localStreams) == 0 {
		return nil
	}
	r := &room.sendRate
	d := &RegulatorDiag{CarriedKbps: int(r.carried), Step: int(r.grade), State: r.state, CutReason: r.cutReason,
		AppLimited: r.limited, EncOutKbps: int(r.output)}
	d.TargetKbps, d.PresetKbps = m.sendRateLocked(room)
	if d.State == "" {
		d.State = stateHold
	}
	for id := range room.localStreams {
		n := 0
		for _, p := range room.paths[id] {
			if r.at.Sub(p.lastSeen) <= feedbackTTL {
				n++
			}
		}
		d.Viewers = max(d.Viewers, n)
	}
	r.cutReason = ""
	return d
}

// The states of the rate control.
const (
	stateProbe   = "probe"   // climbing toward what the link may carry
	stateHold    = "hold"    // keeping the rate
	stateBackoff = "backoff" // it just cut
	stateRecover = "recover" // winning back what cuts took
)

// rateDecision is what one rate tick saw and did.
type rateDecision struct {
	from, to, carried float64
	own, level        congestion // the grade of the node's own send queue, and the one acted on
	viewer            viewerReport
}

// reason names why the tick cut the rate.
func (d rateDecision) reason() string {
	cut := 1.0
	switch d.level {
	case pathMild:
		cut = rateCutMild
	case pathHeavy:
		cut = rateCutHeavy
	case pathFlood:
		cut = rateCutFlood
	}
	switch {
	case d.carried > 0 && d.to <= rateObserved*d.carried+0.5 && rateObserved*d.carried < 0.98*cut*d.from:
		return "carried"
	case d.own >= pathMild && d.own >= d.viewer.fb.Level:
		return "queue"
	case d.viewer.fb.DelayMs >= rateFullMs:
		return "delay"
	}
	return "loss"
}

// noteDecisionLocked keeps what a rate tick did for the statistics, and tells a cut and a change
// of state in a line of its own.
func (m *CallManager) noteDecisionLocked(r *sendRateState, d rateDecision) {
	state, reason := stateHold, ""
	switch {
	case d.from > 0 && d.to < d.from-0.5:
		state, reason = stateBackoff, d.reason()
		r.cutReason = reason
	case d.from > 0 && d.to > d.from+0.5 && r.fast:
		state = stateRecover
	case d.from > 0 && d.to > d.from+0.5:
		state = stateProbe
	}
	changed := state != r.state
	r.state, r.grade = state, d.level
	if reason == "" && !changed {
		return
	}
	m.logger.Info("Stream event", "event", "regulator", "state", state, "reason", reason, "from_kbps", int(d.from),
		"kbps", int(d.to), "carried_kbps", int(d.carried), "step", int(d.level), "app_limited", r.limited,
		"enc_kbps", int(r.output), "viewer", calllog.Peer(d.viewer.viewer), "viewer_step", int(d.viewer.fb.Level),
		"viewer_kbps", d.viewer.fb.Kbps, "viewer_loss", int(math.Round(d.viewer.fb.Loss*100)), "viewer_delay_ms", d.viewer.fb.DelayMs)
}

// LinkDiag is the way a stream's media takes from or to this node.
type LinkDiag struct {
	// Path is the path to the other end of the stream, when HasPath: the first viewer fed by an own
	// stream, the parent of a watched one.
	Path    transport.PathInfo
	HasPath bool
	// CwndKbps is the rate the carrier's congestion window allows over its round trip.
	CwndKbps int
	// MaxBurst is the most media datagrams sent within 10 ms since the last read.
	MaxBurst int
	// PortQueue and PortQueueMax are the node's queue of call media waiting for the call.
	PortQueue, PortQueueMax int
	// Drops is what the node lost on its own side of its links since it started, when HasDrops.
	Drops    transport.LinkDrops
	HasDrops bool
	// ClockCorrection is how far the transport's clock is ahead of the local one.
	ClockCorrection time.Duration
}

// linkDiagLocked is the way of a stream (nil: a stream the node neither sends nor watches).
func (m *CallManager) linkDiagLocked(room *ActiveRoomState, streamID string) *LinkDiag {
	var other types.PeerID
	if _, own := room.localStreams[streamID]; own {
		if kids := room.StreamEngine.GetDownstream(streamID, m.selfID); len(kids) > 0 {
			other = kids[0]
		} else {
			for v := range room.paths[streamID] {
				other = v
				break
			}
		}
	} else if room.watching[streamID] {
		other, _ = room.StreamEngine.GetUpstream(streamID, m.selfID)
	} else {
		return nil
	}
	l := &LinkDiag{}
	if t, ok := m.sender.(transport.PathTeller); ok && other != (types.PeerID{}) {
		l.Path, l.HasPath = t.PathInfo(other)
	}
	if rtt := l.Path.CarrierRTT; l.Path.HasCarrier && rtt > 0 {
		l.CwndKbps = int(float64(l.Path.CwndBytes) * 8 / 1000 / rtt.Seconds())
	}
	if b, ok := m.sender.(transport.BurstMeter); ok {
		l.MaxBurst = b.TakeBurstPeak()
	}
	if g, ok := m.sender.(transport.PortGauge); ok {
		l.PortQueue, l.PortQueueMax = g.PortQueue()
	}
	if c, ok := m.sender.(transport.DropCounter); ok {
		l.Drops, l.HasDrops = c.LinkDrops(), true
	}
	if c, ok := m.sender.(transport.ClockCorrector); ok {
		l.ClockCorrection = c.ClockCorrection()
	}
	return l
}

// sentFeedbackLocked is what the node last reported on a stream it watches (nil: nothing).
func (m *CallManager) sentFeedbackLocked(room *ActiveRoomState, streamID string) *media.Feedback {
	fb, ok := room.sentFeedback[streamID]
	if !ok {
		return nil
	}
	return &fb
}

// pathEventsLocked tells every change of the path to a member of the call, at once.
func (m *CallManager) pathEventsLocked(room *ActiveRoomState, now time.Time) {
	t, ok := m.sender.(transport.PathTeller)
	if !ok {
		return
	}
	for peer := range room.ConnectedPeers {
		if peer == m.selfID {
			continue
		}
		var at seenPath
		if id, kind, ok := t.ActivePath(peer); ok {
			at = seenPath{id: id, kind: kind}
		}
		if at != (seenPath{}) {
			if was, known := room.mediaPaths[peer]; known && was != at {
				m.pathChangedLocked(room, peer, now)
			}
			room.mediaPaths[peer] = at
		}
		if at == room.seenPaths[peer] {
			continue
		}
		room.seenPaths[peer] = at
		kind := at.kind
		if kind == "" {
			kind = "none"
		}
		m.logger.Info("Stream event", "event", "path", "path", kind, "path_id", at.id, "peer", calllog.Peer(peer))
	}
}

// pathSettle is how long after a change of path the viewers' reports are not taken to cut by:
// what they measured then lay partly on the old path.
const pathSettle = time.Second

// pathChangedLocked takes in that the media to or from a member goes another way now. What was
// measured on the old path is forgotten: by the meters of the streams that come from the member,
// and by the rate control of the node's own streams that go to it. The rate stays, and is climbed
// from there as after cuts, a short ramp on the new path.
func (m *CallManager) pathChangedLocked(room *ActiveRoomState, peer types.PeerID, now time.Time) {
	if peer == room.Coordinator {
		room.coordMoved = now
	}
	for id := range room.watching {
		if up, ok := room.StreamEngine.GetUpstream(id, m.selfID); ok && up == peer && room.Dispatcher != nil {
			room.Dispatcher.PathChanged(id)
		}
	}
	feeds, preset := false, 0
	for id, ann := range room.localStreams {
		preset += ann.BitrateKbps
		sm, _ := room.StreamEngine.GetStreamManifest(id)
		for viewer, p := range room.paths[id] {
			if viewer == peer || sm != nil && inSubtree(sm, peer, viewer) {
				p.n, feeds = 0, true // its grades of the old path tell nothing
				delete(room.feedback[id], viewer)
			}
		}
		feeds = feeds || slices.Contains(room.StreamEngine.GetDownstream(id, m.selfID), peer)
	}
	if !feeds {
		return
	}
	r := &room.sendRate
	r.carried, r.ceiling, r.clean = 0, 0, 0
	r.from = float64(preset)
	r.settleUntil = now.Add(pathSettle)
}

// seenPath is a path as it was last told; the zero value is none.
type seenPath struct {
	id   uint64
	kind string
}

// overflowEventLocked tells that a queue overflowed, at most once a second, with what was dropped
// since it was told last.
func (m *CallManager) overflowEventLocked(room *ActiveRoomState, now time.Time) {
	if now.Sub(room.overflowAt) < time.Second {
		return
	}
	var drops transport.LinkDrops
	if c, ok := m.sender.(transport.DropCounter); ok {
		drops = c.LinkDrops()
	}
	queued, _ := room.videoPressure()
	args := linkDropArgs(drops, room.overflowDrops)
	video := queued - min(queued, room.overflowVideo)
	newDrops := drops.Port > room.overflowDrops.Port || drops.Session > room.overflowDrops.Session ||
		drops.Carrier > room.overflowDrops.Carrier || drops.Rate > room.overflowDrops.Rate
	if !newDrops && video == 0 {
		// a session that closed took its counts: start from what there is now
		room.overflowDrops, room.overflowVideo = drops, queued
		return
	}
	room.overflowAt, room.overflowDrops, room.overflowVideo = now, drops, queued
	m.logger.Info("Stream event", "event", "overflow", "port", args[1], "session", args[3], "carrier", args[5], "rate", args[7],
		"send_queue", video)
}
