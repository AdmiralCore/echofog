package call

import (
	"encoding/binary"
	"log/slog"
	"slices"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/internal/calllog"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/signaling"
	"github.com/echofog/echofog-core/internal/services/call/transport"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/echofog/echofog-core/pkg/videolayer"
)

// Recovery of a stream after loss without a keyframe, on its tree (services.md 9.1). A viewer's
// dispatcher asks its parent with ref_invalidate; a relay passes the oldest of what its children
// ask up, once in refUpInterval; the broadcaster has its encoder code the next picture without
// those after after_ts, and answers what the encoder cannot with a keyframe.

const (
	refUpInterval = 100 * time.Millisecond
	refPerSecond  = 4          // ref_invalidate taken from a child for a stream
	refHorizon    = 2 * 90_000 // RTP ticks: further behind the newest picture cannot be served
)

// RefEncoder is a LocalEncoder that can code its next picture without those after a given one.
type RefEncoder interface {
	LocalEncoder
	// RefRecovery reports whether this encoder, on this device, can. It must not call back into
	// the manager.
	RefRecovery() bool
	// InvalidateRefs has the next picture refer to none newer than the one with RTP timestamp
	// afterTS, and marks it a recovery frame. false: it cannot serve this.
	InvalidateRefs(afterTS uint32) bool
}

// refWindowFrames is how many of its newest frames an encoder of a width x height stream can leave
// out: 2·DPB−2 of a buffer of 8 pictures up to 2560x1440, of 5 above it.
func refWindowFrames(width, height int) int {
	if width*height > 2560*1440 {
		return 8
	}
	return 14
}

// setRefRecovery tells the dispatcher what an announcement says of recovery.
func setRefRecovery(d *media.MediaDispatcher, ann signaling.StreamAnnouncePayload) {
	d.SetRefWindow(ann.StreamID, refWindowFrames(ann.Width, ann.Height))
	d.SetRefRecovery(ann.StreamID, ann.RefRecovery)
}

// refReachesLocked reports whether a recovery frame can answer a child's ref_invalidate if we pass
// it up now: by the time it reaches the broadcaster, the frames the child has seen and those made
// while the ask came to us, waits here and goes on are to be inside the encoder's window. With a
// stream announced at more frames a second than it sends, this errs to a keyframe.
func (m *CallManager) refReachesLocked(room *ActiveRoomState, from types.PeerID, p signaling.RefInvalidatePayload, now time.Time) bool {
	up, ok := room.StreamEngine.GetUpstream(p.StreamID, m.selfID)
	if !ok {
		return true // nowhere to pass it, nor a keyframe request
	}
	ann := room.announces[p.StreamID]
	fps := ann.FPS
	if fps <= 0 {
		fps = 60
	}
	trip := m.pathRTTLocked(from) + m.pathRTTLocked(up)
	if s := room.refUp[p.StreamID]; s != nil {
		trip += max(0, refUpInterval-now.Sub(s.sent))
	}
	step := int64(90_000 / fps)
	ticks := int64(int32(p.SeenTS-p.AfterTS)) + int64(trip*90_000/time.Second)
	return ticks <= int64(refWindowFrames(ann.Width, ann.Height))*step+step/2
}

// pathRTTLocked is the round trip to a peer, 0 when the transport cannot tell.
func (m *CallManager) pathRTTLocked(peer types.PeerID) time.Duration {
	if t, ok := m.sender.(transport.PathTimer); ok {
		if rtt, known := t.PathRTT(peer); known {
			return rtt
		}
	}
	return 0
}

// refUpState is what a relay passes up a stream of its children's ref_invalidate.
type refUpState struct {
	pending             bool
	after, seen         uint32
	sent                time.Time
	sentAfter, sentSeen uint32
	sends               int
}

type refChild struct {
	stream string
	peer   types.PeerID
}

// refSent is what the capture of a role has sent of a stream, for the requests to be judged by.
type refSent struct {
	stream string
	newest uint32
	keyed  bool // a keyframe went: its timestamp
	keyTS  uint32
	rec    bool // a recovery frame went: its timestamp and base
	recTS  uint32
	base   uint32
}

type refSources struct {
	mu     sync.Mutex
	byRole map[string]refSent
}

// noteSentRTP follows a packet of our own capture on its way out.
func (m *CallManager) noteSentRTP(role string, packet []byte) {
	if len(packet) < 12 {
		return
	}
	m.mu.RLock()
	var stream string
	if _, ok := m.encoders[role].(RefEncoder); ok && m.activeRoom != nil {
		stream = m.activeRoom.localByRole[role]
	}
	m.mu.RUnlock()
	if stream == "" {
		return
	}
	ts := binary.BigEndian.Uint32(packet[4:8])
	base, rec := videolayer.FindRecovery(packet)
	mark, _, marked := videolayer.Find(packet)
	m.refSrc.mu.Lock()
	defer m.refSrc.mu.Unlock()
	if m.refSrc.byRole == nil {
		m.refSrc.byRole = make(map[string]refSent)
	}
	s := m.refSrc.byRole[role]
	if s.stream != stream {
		s = refSent{stream: stream}
	}
	s.newest = ts
	if marked && mark.Key {
		s.keyed, s.keyTS = true, ts
	}
	if rec {
		s.rec, s.recTS, s.base = true, ts, base
	}
	m.refSrc.byRole[role] = s
}

// sendRefInvalidate passes on what our dispatcher asks for a stream it watches; when we relay the
// stream too, it goes with what our children ask, within the same interval.
func (m *CallManager) sendRefInvalidate(streamID string, after, seen uint32) {
	m.mu.Lock()
	if room := m.activeRoom; room != nil && room.StreamEngine != nil {
		p := signaling.RefInvalidatePayload{StreamID: streamID, AfterTS: after, SeenTS: seen}
		if len(room.StreamEngine.GetDownstream(streamID, m.selfID)) > 0 {
			m.mergeRefUpLocked(room, p, m.now())
		} else {
			m.refUpLocked(room, streamID, p)
		}
	}
	m.unlockAndFlush()
}

// refUpLocked sends a ref_invalidate to the stream's parent, as a NACK goes: as a datagram and by
// stream. It reports whether there was a parent to send it to.
func (m *CallManager) refUpLocked(room *ActiveRoomState, streamID string, p signaling.RefInvalidatePayload) bool {
	up, ok := room.StreamEngine.GetUpstream(streamID, m.selfID)
	if !ok {
		return false
	}
	b, err := m.encodeLocked(room, signaling.ActionRefInvalidate, p)
	if err != nil {
		m.warnOnce("encode:refinv", "Failed to encode call signal", "action", signaling.ActionRefInvalidate, "err", err)
		return false
	}
	ob := room.Dispatcher.Outbox()
	b = m.sealSignalLocked(room, up, b)
	ob.Send(up, media.ClassAudio, transport.SignalLossy, b)
	ob.Send(up, media.ClassControl, transport.Signal, b)
	return true
}

// handleRefInvalidateLocked takes a ref_invalidate from our child on the stream: the broadcaster
// serves it, a relay passes it up.
func (m *CallManager) handleRefInvalidateLocked(room *ActiveRoomState, from types.PeerID, p signaling.RefInvalidatePayload, now time.Time) {
	id := p.StreamID
	sm, ok := room.StreamEngine.GetStreamManifest(id)
	if !ok || sm.ParentMap[from] != m.selfID {
		m.debugOnce("ref-stranger:"+id, "Ignored ref_invalidate from a peer that is not our child on the stream",
			"stream", id, "from", calllog.Peer(from))
		return
	}
	key := refChild{id, from}
	if room.refFrom == nil {
		room.refFrom = make(map[refChild][]time.Time)
	}
	times := slices.DeleteFunc(room.refFrom[key], func(t time.Time) bool { return now.Sub(t) >= time.Second })
	if len(times) >= refPerSecond {
		room.refFrom[key] = times
		return
	}
	room.refFrom[key] = append(times, now)
	if ann, local := room.localStreams[id]; local {
		m.serveRefLocked(room, id, captureRole(ann.MediaType), p, now)
		return
	}
	if !m.refReachesLocked(room, from, p, now) {
		m.lim.Log(m.logger, slog.LevelInfo, "ref-far:"+id, "Stream event", "event", "ref-too-far", "stream", id, "child", calllog.Peer(from))
		m.handleKeyframeRequestLocked(room, from, id, now)
		return
	}
	m.mergeRefUpLocked(room, p, now)
}

// mergeRefUpLocked joins a ref_invalidate to what waits to go up its stream, and sends it if the
// interval allows.
func (m *CallManager) mergeRefUpLocked(room *ActiveRoomState, p signaling.RefInvalidatePayload, now time.Time) {
	id := p.StreamID
	if room.refUp == nil {
		room.refUp = make(map[string]*refUpState)
	}
	s := room.refUp[id]
	if s == nil {
		s = &refUpState{}
		room.refUp[id] = s
	}
	if !s.pending {
		s.pending, s.after, s.seen = true, p.AfterTS, p.SeenTS
	} else {
		if int32(p.AfterTS-s.after) < 0 {
			s.after = p.AfterTS
		}
		if int32(p.SeenTS-s.seen) > 0 {
			s.seen = p.SeenTS
		}
	}
	m.flushRefUpLocked(room, id, s, now)
}

func (m *CallManager) flushRefUpLocked(room *ActiveRoomState, id string, s *refUpState, now time.Time) {
	if !s.pending || now.Sub(s.sent) < refUpInterval {
		return
	}
	s.pending = false
	if m.refUpLocked(room, id, signaling.RefInvalidatePayload{StreamID: id, AfterTS: s.after, SeenTS: s.seen}) {
		s.sent, s.sentAfter, s.sentSeen = now, s.after, s.seen
		s.sends++
	}
}

// refTickLocked sends up what was held back for the interval, forgets ended streams, and announces
// our own again when what their encoders can do has changed: a driver that refused a call, layers
// lowered to one.
func (m *CallManager) refTickLocked(room *ActiveRoomState, now time.Time) {
	for _, ann := range room.localStreams {
		m.reannounceRecoveryLocked(room, captureRole(ann.MediaType))
	}
	for id, ann := range room.announces {
		up, ok := room.StreamEngine.GetUpstream(id, m.selfID)
		room.Dispatcher.SetRefBehindRelay(id, ok && up != ann.Broadcaster)
	}
	for id, s := range room.refUp {
		if _, ok := room.StreamEngine.GetStreamManifest(id); !ok {
			delete(room.refUp, id)
			continue
		}
		m.flushRefUpLocked(room, id, s, now)
	}
	for k, times := range room.refFrom {
		if len(times) == 0 || now.Sub(times[len(times)-1]) >= time.Second {
			delete(room.refFrom, k)
		}
	}
}

// serveRefLocked answers a ref_invalidate for our own stream: nothing when a keyframe or a recovery
// frame sent since the asker looked covers it, the encoder otherwise, a keyframe when that cannot.
func (m *CallManager) serveRefLocked(room *ActiveRoomState, id, role string, p signaling.RefInvalidatePayload, now time.Time) {
	m.refSrc.mu.Lock()
	s := m.refSrc.byRole[role]
	m.refSrc.mu.Unlock()
	enc, ok := m.encoders[role].(RefEncoder)
	if !ok || !enc.RefRecovery() || s.stream != id || int32(s.newest-p.AfterTS) > refHorizon {
		m.handleKeyframeRequestLocked(room, m.selfID, id, now)
		return
	}
	if s.keyed && int32(s.keyTS-p.SeenTS) > 0 {
		return // on its way: coding from before it is no longer possible, and another is not needed
	}
	if s.rec && int32(s.recTS-p.SeenTS) > 0 && int32(p.AfterTS-s.base) >= 0 {
		return
	}
	m.logger.Info("Stream event", "event", "ref-invalidate", "stream", id)
	m.later(func() {
		if !enc.InvalidateRefs(p.AfterTS) {
			m.previewKeyframe(id) // our own stream's keyframe, within the serve interval
		}
	})
}
