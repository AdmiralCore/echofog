package call

import (
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// One temporal layer while one viewer watches (E30-LAYERS-1V1-1). One layer codes a better picture
// at the same bitrate, but leaves nothing to take out for a viewer whose path cannot carry the
// whole stream (layers.go). With a single viewer fed by this node over a direct link no relay would
// take anything out, so the stream's own encoder is asked for one layer. A second viewer, a relay
// circuit or another feeder bring all layers back at once; one layer comes again only after a
// single viewer has been alone for oneLayerBackAfter, so a viewer coming and going does not flap
// it. Nothing of this travels: it is the broadcaster's own choice. It is off unless the
// environment says adaptiveLayersSwitch=1.
const adaptiveLayersSwitch = "ECHOFOG_ADAPTIVE_LAYERS"

const oneLayerBackAfter = 30 * time.Second

// LayeredEncoder is a LocalEncoder whose count of temporal layers the call may set: 1 for one
// layer, 0 for all it was made with.
type LayeredEncoder interface {
	LocalEncoder
	SetTemporalLayers(n int)
}

func adaptiveLayersWanted() bool { return os.Getenv(adaptiveLayersSwitch) == "1" }

// oneViewerRule decides between one layer and all of them.
type oneViewerRule struct {
	one   bool
	held  bool      // there was a crowd: one layer waits for oneLayerBackAfter alone
	since time.Time // alone since then, while held
}

// step takes who watches now (see watchersOf; neither: nobody) and reports whether the stream
// should have one layer. With nobody watching nothing changes.
func (r *oneViewerRule) step(single, crowd bool, now time.Time) bool {
	switch {
	case crowd:
		r.one, r.held, r.since = false, true, time.Time{}
	case !single:
		r.since = time.Time{}
	case r.one:
	case !r.held:
		r.one = true
	case r.since.IsZero():
		r.since = now
	case now.Sub(r.since) >= oneLayerBackAfter:
		r.one, r.held, r.since = true, false, time.Time{}
	}
	return r.one
}

// watchersOf says who watches a stream of ours: single is one viewer, fed by us alone over a direct
// link; crowd is anything more, or anyone reached through another node.
func watchersOf(subs, children []types.PeerID, self types.PeerID, relayed func(types.PeerID) bool) (single, crowd bool) {
	others := slices.DeleteFunc(slices.Clone(subs), func(p types.PeerID) bool { return p == self })
	if len(others) == 0 {
		return false, false
	}
	single = len(others) == 1 && len(children) == 1 && children[0] == others[0] && !relayed(others[0])
	return single, !single
}

// oneViewerState is the rule of one stream of ours and what its encoder was last told.
type oneViewerState struct {
	rule oneViewerRule
	enc  LayeredEncoder
	one  bool
	want atomic.Int32 // the layers decided last
	send sync.Mutex   // one call to the encoder at a time
}

// tell is the call that gives the encoder its layers once the manager's lock is released. Such calls
// may run in any order, so each hands over what was decided last.
func (s *oneViewerState) tell(n int) func() {
	s.want.Store(int32(n))
	enc := s.enc
	return func() {
		s.send.Lock()
		defer s.send.Unlock()
		enc.SetTemporalLayers(int(s.want.Load()))
	}
}

// oneViewerLocked tells the encoders of our streams how many layers who watches them calls for.
// It runs on every change of a stream's tree, before a viewer's key picture is asked for, and with
// the rate loop (a path that turns relayed, the end of the wait). m.mu must be held.
func (m *CallManager) oneViewerLocked(room *ActiveRoomState, now time.Time) {
	if !m.adaptiveLayers {
		return
	}
	for id, ann := range room.localStreams {
		enc, ok := m.encoders[captureRole(ann.MediaType)].(LayeredEncoder)
		if !ok {
			continue
		}
		sm, ok := room.StreamEngine.GetStreamManifest(id)
		if !ok {
			continue
		}
		s := room.oneViewer[id]
		if s == nil {
			if room.oneViewer == nil {
				room.oneViewer = make(map[string]*oneViewerState)
			}
			s = &oneViewerState{}
			room.oneViewer[id] = s
		}
		single, crowd := watchersOf(sm.Subscribers, room.StreamEngine.GetDownstream(id, m.selfID), m.selfID, m.relayedLocked)
		one := s.rule.step(single, crowd, now)
		if s.enc != enc {
			s.enc, s.one = enc, false // a new encoder starts with all its layers
		}
		if one == s.one {
			continue
		}
		s.one = one
		n := 0
		if one {
			n = 1
		}
		m.logger.Info("Temporal layers of our stream follow who watches", "stream", id, "one_layer", one,
			"subscribers", len(sm.Subscribers))
		m.later(s.tell(n))
	}
}
