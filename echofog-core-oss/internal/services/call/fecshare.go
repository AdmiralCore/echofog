package call

import (
	"time"

	"github.com/echofog/echofog-core/internal/services/call/media"
)

// The broadcaster chooses the parity share of each of its streams once a rate tick, by the share of units its viewers
// did not get the first time (media.Feedback.FirstLoss), the worst of those whose path is their stream's: a viewer found
// weak does not put its parity on everybody. A path that loses next to nothing gets no parity, so the first moment of
// a loss is left to NACKs. The share rises at once and comes down a step after fecShareHold below it, and is not raised
// while a queue grows: more parity would only fill it. What parity takes comes out of the encoder's bitrate: with a
// share p it gets (1+fecRateParity)/(1+p) of a rate at fecRateParity, and never more than its preset.
const (
	// fecShareHold is how long a stream's loss stays below its parity share before the share comes a step down.
	fecShareHold = 5 * time.Second
	// fecRateParity is the parity a preset is counted with: the encoder gets all of its preset up to it.
	fecRateParity = 0.10
)

// fecShares are the parity shares there are, and fecLosses the first loss from which each is taken.
var (
	fecShares = [...]float64{0, 0.05, 0.10, 0.20}
	fecLosses = [...]float64{0, 0.002, 0.007, 0.015}
)

// fecShare is the parity share of one stream.
type fecShare struct {
	step  int       // in fecShares
	below time.Time // since when the loss asks for less; zero: it does not
	delay int       // the viewers' longest queue the tick before, ms
}

func (f *fecShare) share() float64 {
	if f == nil {
		return 0
	}
	return fecShares[f.step]
}

// factor is what the encoder gets of a rate at fecRateParity with this share.
func (f *fecShare) factor() float64 { return (1 + fecRateParity) / (1 + f.share()) }

// next takes a rate tick: loss is the worst first loss of the viewers that count, delay their longest queue in ms,
// queued whether the node's own queue is behind.
func (f *fecShare) next(loss float64, delay int, queued bool, now time.Time) {
	queued = queued || delay >= rateFullMs && delay >= f.delay+rateSlopeMs
	f.delay = delay
	want := 0
	for i, from := range fecLosses {
		if loss >= from {
			want = i
		}
	}
	switch {
	case want >= f.step:
		f.below = time.Time{}
		if !queued {
			f.step = want
		}
	case f.below.IsZero():
		f.below = now
	case now.Sub(f.below) >= fecShareHold:
		f.step--
		f.below = now
	}
}

// fecLossLocked is what a local stream's parity share goes by: the worst first loss and the longest queue of its
// viewers' fresh reports, those of weak viewers only while no other viewer is heard from.
func (m *CallManager) fecLossLocked(room *ActiveRoomState, streamID string, now time.Time) (loss float64, delay int) {
	paths := room.paths[streamID]
	fresh := m.freshFeedbackLocked(room, streamID, now)
	others := false
	for _, p := range paths {
		others = others || !p.weak && now.Sub(p.lastSeen) <= 2*feedbackTTL
	}
	for _, r := range fresh {
		if p := paths[r.viewer]; others && p != nil && p.weak {
			continue
		}
		loss, delay = max(loss, r.fb.FirstLoss), max(delay, r.fb.DelayMs)
	}
	return loss, delay
}

// fecTickLocked sets the parity share of every local stream; ownQueue is how backed up this node's own queue is.
func (m *CallManager) fecTickLocked(room *ActiveRoomState, ownQueue media.Congestion, now time.Time) {
	for id := range room.fec {
		if _, ok := room.localStreams[id]; !ok {
			delete(room.fec, id)
		}
	}
	for id := range room.localStreams {
		f := room.fec[id]
		if f == nil {
			if room.fec == nil {
				room.fec = make(map[string]*fecShare)
			}
			f = &fecShare{}
			room.fec[id] = f
		}
		loss, delay := m.fecLossLocked(room, id, now)
		f.next(loss, delay, ownQueue >= media.PathHold, now)
		room.Dispatcher.SetParityShare(id, f.share())
	}
}

// fecRoom is what the shares set make of the local streams together.
type fecRoom struct {
	factor float64 // what the encoders get of a rate at fecRateParity, the streams weighed by their presets
	weight float64 // the presets, each times its factor
	cap    float64 // the presets, each less what parity above fecRateParity takes of it
}

func (m *CallManager) fecRoomLocked(room *ActiveRoomState) (r fecRoom) {
	presets := 0.0
	for id, ann := range room.localStreams {
		kbps, f := float64(ann.BitrateKbps), room.fec[id].factor()
		presets += kbps
		r.weight += kbps * f
		r.cap += kbps * min(f, 1)
	}
	r.factor = r.weight / presets
	return r
}

// reparity moves the rate, the encoders' video, by a change of the parity shares, so that what goes on the path stays
// the same: more parity, less video. A rate at its cap is the preset's, not the path's: it goes to the new cap. What
// the control remembers of the path is in the same video and moves along.
func (r *sendRateState) reparity(was, set fecRoom, floor float64) {
	if was.factor == set.factor && was.cap == set.cap {
		return
	}
	by := set.factor / was.factor
	if r.kbps >= was.cap-0.5 {
		r.kbps = set.cap
	} else {
		r.kbps = min(max(r.kbps*by, min(floor, set.cap)), set.cap)
	}
	r.ceiling, r.carried, r.from, r.probeFrom = r.ceiling*by, r.carried*by, r.from*by, r.probeFrom*by
}
