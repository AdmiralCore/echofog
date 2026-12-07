//go:build !android && !ios

package call

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/echofog/echofog-core/internal/services/call/bridge"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/rewind"
	"github.com/echofog/echofog-core/pkg/api/types"
)

// Going back in a stream and clips (MSG-REWIND-1a), desktop only. The node keeps, per watched stream, a ring of
// the RTP packets it received (rewind.Ring, bounded by the memory it holds). Going back plays them again on the
// stream's own playback tracks, paced as they arrived; the live stream meanwhile goes only to the
// ring. A clip is cut from the ring into an MP4. Nothing here decodes: the webview still does, from
// the same packets.

const (
	// clipKeyframeInterval is how often the source asks its own encoder for a key picture while
	// going back is on and somebody watches: the buffer starts again from key pictures. It counts from the
	// last key picture made for any reason (a viewer's request too), and it is also the step a going back
	// lands with (PIC-KF-1: a key picture every two seconds costs the picture its evenness).
	clipKeyframeInterval = 10 * time.Second
	// clipKeyframeMaxGap is the longest a stream goes without one while the rate control cuts: the periodic
	// request waits for a calmer moment, but a viewer's ring is never left without a start for longer.
	clipKeyframeMaxGap = 30 * time.Second
	// clipCutShare: a rate under this share of the presets' ceiling is a cut (as the state "backoff" is).
	clipCutShare = 0.85
	// clipKeep is how long an exported clip file stays before the next export removes it.
	clipKeep = time.Hour
	// clipLeaveKeep is how long a clip file stays when its call ends: it may still be being sent.
	clipLeaveKeep = 2 * time.Minute
)

type rewindStream struct {
	ring        *rewind.Ring
	broadcaster types.PeerID
	rewound     bool
	behind      time.Duration
	cancel      context.CancelFunc // the replay in progress
}

// rewindConfig is what the app sets once; a room takes it when it starts.
type rewindConfig struct {
	budget  int
	clipMax int
	clipDir string
	gate    func() bool // the room's switch "clips": nil is open (MSG-REWIND-1b)
}

func defaultRewindConfig() rewindConfig {
	return rewindConfig{budget: rewind.DefaultBudget, clipMax: DefaultClipMaxBytes,
		clipDir: filepath.Join(os.TempDir(), "echofog-clips")}
}

// rewindHub holds the rings of one room. Its lock is its own (never the manager's), so the media
// path, which runs for every unit, does not wait for the room.
type rewindHub struct {
	mu          sync.Mutex
	now         func() time.Time
	sink        rewindSink
	askKeyframe func(streamID string)
	budget      int
	clipMax     int
	clipDir     string
	streams     map[string]*rewindStream
	forbidden   map[string]bool // clips banned: no export
	off         map[string]bool // going back switched off: nothing is kept
	gate        func() bool     // the room's switch "clips", read at every export; nil is open
	shut        bool
}

func newRewindHub(now func() time.Time, cfg rewindConfig) *rewindHub {
	return &rewindHub{now: now, budget: cfg.budget, clipMax: cfg.clipMax, clipDir: cfg.clipDir,
		streams: map[string]*rewindStream{}, forbidden: map[string]bool{}, off: map[string]bool{}, gate: cfg.gate}
}

// setSink gives the hub the tracks of a new bridge.
func (h *rewindHub) setSink(s rewindSink) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.sink = s
}

func (h *rewindHub) closed() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.shut
}

// streamLocked returns the ring of a stream, making it when there is room for another: only as many
// as there are playback slots, so a source that announces many streams cannot grow the memory.
func (h *rewindHub) streamLocked(id string, from types.PeerID) *rewindStream {
	if s := h.streams[id]; s != nil {
		return s
	}
	if len(h.streams) >= bridge.VideoSlots {
		return nil
	}
	s := &rewindStream{ring: rewind.NewRing(h.budget), broadcaster: from}
	h.streams[id] = s
	applyRewindMemoryLimit(h.budget)
	h.rebalanceLocked()
	return s
}

// rebalanceLocked shares the byte budget among the rings.
func (h *rewindHub) rebalanceLocked() {
	if len(h.streams) == 0 {
		return
	}
	each := h.budget / len(h.streams)
	for _, s := range h.streams {
		s.ring.SetBudget(each)
	}
}

// packet keeps one unit of a watched stream (when clips are allowed) and says whether the live feed
// may play it now, and where.
func (h *rewindHub) packet(audio bool, p *media.MediaPacket) (live bool, sink rewindSink) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.shut {
		return false, nil
	}
	if h.sink == nil {
		return true, nil // nobody to replay to or to cut a clip for: nothing is kept
	}
	if h.off[p.StreamID] {
		return true, h.sink // not buffered: the live feed plays
	}
	s := h.streamLocked(p.StreamID, p.Broadcaster)
	if s == nil {
		return true, h.sink
	}
	kind := rewind.Video
	if audio {
		kind = rewind.Audio
	}
	s.ring.Append(kind, p.Payload, h.now())
	return !s.rewound, h.sink
}

func (h *rewindHub) state(id string) RewindStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := RewindStatus{Allowed: !h.forbidden[id], Enabled: !h.off[id]}
	if s := h.streams[id]; s != nil {
		st.Window = windowOf(s.ring.Window(h.now()))
		st.Rewound, st.Behind = s.rewound, s.behind
	}
	return st
}

// rewindTo plays the stream from the newest key picture at least back before now.
func (h *rewindHub) rewindTo(id string, back time.Duration) (RewindStatus, error) {
	if back <= 0 {
		return RewindStatus{}, ErrClipLength
	}
	h.mu.Lock()
	if h.shut {
		h.mu.Unlock()
		return RewindStatus{}, ErrNoWindow
	}
	if h.off[id] {
		h.mu.Unlock()
		return RewindStatus{}, ErrRewindOff
	}
	s := h.streams[id]
	if s == nil || h.sink == nil {
		h.mu.Unlock()
		return RewindStatus{}, ErrNoWindow
	}
	now := h.now()
	cur, actual, short := s.ring.SeekBefore(back, now)
	// PIC-KF-2: the replay starts at the key picture before the target but the viewer lands on the target
	target := now.Add(-back)
	if short {
		target = time.Time{} // the window is shorter than asked: from the oldest key picture, at pace
	} else {
		actual = back
	}
	if cur == nil {
		h.mu.Unlock()
		return RewindStatus{}, ErrNoWindow
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.rewound, s.behind = cancel, true, actual
	st := RewindStatus{Window: windowOf(s.ring.Window(now)), Rewound: true, Behind: actual, Short: short, Allowed: !h.forbidden[id], Enabled: true}
	sink, from := h.sink, s.broadcaster
	h.mu.Unlock()
	go h.replay(ctx, id, from, cur, sink, target)
	return st, nil
}

// replay plays a cursor's packets on the stream's tracks at the pace they arrived, renumbering the
// sequence (the stream the viewer saw may have holes; the decoder must not see them as loss). It
// follows the ring to its end and goes on as new packets come, so it stays the same time behind
// live; when the ring drops what it was reading, it goes back to live.
//
// The cursor starts at the key picture before the target (the ring has them every 10 s): what arrived before the
// target is handed to the decoder at once, without pauses, and without its sound; the pace starts at the first
// packet from the target on (PIC-KF-2). A zero target plays everything at pace.
func (h *rewindHub) replay(ctx context.Context, id string, from types.PeerID, cur *rewind.Cursor, sink rewindSink, target time.Time) {
	sink.Rebase(id)
	var vseq, aseq uint16
	var buf []byte
	var first, base time.Time
	for ctx.Err() == nil {
		p, kind, at, ok := cur.Next(buf)
		if !ok {
			if cur.Dropped() {
				_ = h.live(id, true)
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
			continue
		}
		buf = p
		if at.Before(target) {
			if kind != rewind.Video {
				continue // the sound of the run-up is not played
			}
			// the run-up: no pause, the decoder catches up with the target
		} else {
			if first.IsZero() {
				first, base = at, time.Now()
			}
			if d := time.Until(base.Add(at.Sub(first))); d > 0 {
				select {
				case <-ctx.Done():
					return
				case <-time.After(d):
				}
			}
		}
		out := append([]byte(nil), p...) // the sink may keep it
		if kind == rewind.Video {
			binary.BigEndian.PutUint16(out[2:], vseq)
			vseq++
			_ = sink.PushRemoteVideo(&media.MediaPacket{Kind: media.FrameVideo, StreamID: id, Broadcaster: from, Payload: out})
		} else {
			binary.BigEndian.PutUint16(out[2:], aseq)
			aseq++
			_ = sink.PushRemoteStreamAudio(&media.MediaPacket{Kind: media.FrameStreamAudio, StreamID: id, Broadcaster: from, Payload: out})
		}
	}
}

// live stops the replay of a stream and lets the live feed through again; a key picture is asked
// for, because the decoder starts again on it.
func (h *rewindHub) live(id string, ask bool) error {
	h.mu.Lock()
	s := h.streams[id]
	if s == nil {
		h.mu.Unlock()
		return ErrNoWindow
	}
	if !s.rewound {
		h.mu.Unlock()
		return nil
	}
	if s.cancel != nil {
		s.cancel()
		s.cancel = nil
	}
	s.rewound, s.behind = false, 0
	sink, askFn := h.sink, h.askKeyframe
	h.mu.Unlock()
	if sink != nil {
		sink.Rebase(id)
	}
	if askFn != nil && ask {
		askFn(id)
	}
	return nil
}

// dropStreamLocked forgets one stream: its replay stops, its ring goes. It says whether the stream
// was being replayed.
func (h *rewindHub) dropStreamLocked(id string) (wasRewound bool) {
	s := h.streams[id]
	if s == nil {
		return false
	}
	if s.cancel != nil {
		s.cancel()
	}
	s.ring.Reset()
	delete(h.streams, id)
	h.rebalanceLocked()
	return s.rewound
}

// forget drops a stream that is not watched any more or has ended.
func (h *rewindHub) forget(id string) {
	h.mu.Lock()
	was := h.dropStreamLocked(id)
	sink := h.sink
	h.mu.Unlock()
	if was && sink != nil {
		sink.Rebase(id) // the tracks carry on with whatever comes next
	}
}

// setAllowed bans or allows clips of a stream. It is the export that is banned and only that: the
// buffer goes on and a viewer can still go back; what was kept while the ban lasted is there to cut
// when it is lifted.
func (h *rewindHub) setAllowed(id string, allowed bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if allowed {
		delete(h.forbidden, id)
	} else {
		h.forbidden[id] = true
	}
}

// setEnabled switches going back in a stream on or off. Off drops what was kept, stops the periodic
// key pictures and brings a viewer of the replay back to live; on starts with an empty buffer.
func (h *rewindHub) setEnabled(id string, enabled bool) {
	h.mu.Lock()
	if enabled {
		delete(h.off, id)
		h.mu.Unlock()
		return
	}
	h.off[id] = true
	was := h.dropStreamLocked(id)
	sink, ask := h.sink, h.askKeyframe
	h.mu.Unlock()
	if was {
		if sink != nil {
			sink.Rebase(id)
		}
		if ask != nil {
			ask(id)
		}
	}
}

func (h *rewindHub) isEnabled(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.off[id]
}

func (h *rewindHub) isAllowed(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.forbidden[id]
}

// close ends the hub with the room.
func (h *rewindHub) close() {
	h.mu.Lock()
	h.shut = true
	for id := range h.streams {
		h.dropStreamLocked(id)
	}
	h.sink = nil
	dir := h.clipDir
	h.mu.Unlock()
	// the clips of earlier calls go; a fresh one may still be on its way to a contact
	purgeClips(dir, time.Now().Add(-clipLeaveKeep))
}

// startupRewindCleanup removes the clip files a run that died left behind.
func startupRewindCleanup(cfg rewindConfig) {
	purgeClips(cfg.clipDir, time.Now().Add(-clipKeep))
}

// export cuts the last last seconds into an MP4 file.
func (h *rewindHub) export(id string, last time.Duration) (Clip, error) {
	// the room's switch is asked first, with no lock held (it reads the app's state), and every time
	h.mu.Lock()
	gate := h.gate
	h.mu.Unlock()
	if gate != nil && !gate() {
		return Clip{}, ErrClipsForbidden // refused in the core, before anything of the buffer is read
	}
	h.mu.Lock()
	if h.forbidden[id] {
		h.mu.Unlock()
		return Clip{}, ErrClipsForbidden // checked before anything is read, not only in the UI
	}
	if last < time.Second || last > MaxClipSeconds*time.Second {
		h.mu.Unlock()
		return Clip{}, ErrClipLength
	}
	if h.off[id] {
		h.mu.Unlock()
		return Clip{}, ErrRewindOff
	}
	s := h.streams[id]
	if s == nil || h.shut {
		h.mu.Unlock()
		return Clip{}, ErrNoWindow
	}
	now := h.now()
	cur, _, short := s.ring.SeekBefore(last, now)
	from := now.Add(-last) // the clip starts here; decoding starts at the key picture before it (PIC-KF-2)
	if short {
		from = time.Time{}
	}
	ok := cur != nil
	dir, limit := h.clipDir, h.clipMax
	h.mu.Unlock()
	if !ok {
		return Clip{}, ErrNoWindow
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return Clip{}, err
	}
	purgeClips(dir, time.Now().Add(-clipKeep))
	f, err := os.CreateTemp(dir, "clip-*.mp4") // 0600: only this user reads it
	if err != nil {
		return Clip{}, err
	}
	info, err := rewind.WriteClip(cur, f, rewind.ClipLimits{MaxBytes: limit, MaxDuration: last, From: from})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		_ = os.Remove(f.Name())
		return Clip{}, err
	}
	// a ban that came while the clip was being cut still wins
	if !h.isAllowed(id) {
		_ = os.Remove(f.Name())
		return Clip{}, ErrClipsForbidden
	}
	return Clip{Path: f.Name(), Info: ClipInfo(info)}, nil
}

// purgeClips removes clip files older than before from dir.
func purgeClips(dir string, before time.Time) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "clip-") || !strings.HasSuffix(e.Name(), ".mp4") {
			continue
		}
		if fi, err := e.Info(); err == nil && fi.ModTime().Before(before) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}

// --- the manager's side -------------------------------------------------------------------------

func (m *CallManager) rewindHubOf() *rewindHub {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if m.activeRoom == nil {
		return nil
	}
	return m.activeRoom.rewind
}

// RewindState says what is kept of a stream the viewer watches and whether it plays from the buffer.
func (m *CallManager) RewindState(streamID string) RewindStatus {
	if h := m.rewindHubOf(); h != nil {
		return h.state(streamID)
	}
	return RewindStatus{Allowed: true}
}

// RewindStream plays a watched stream again from the newest key picture at least back before now.
// The status says how far back it really is, and whether that is less than asked for.
func (m *CallManager) RewindStream(streamID string, back time.Duration) (RewindStatus, error) {
	h := m.rewindHubOf()
	if h == nil {
		return RewindStatus{}, ErrNotInCall
	}
	return h.rewindTo(streamID, back)
}

// ReturnToLive goes back to the live stream; the decoder starts again on a key picture, asked for
// from the source.
func (m *CallManager) ReturnToLive(streamID string) error {
	h := m.rewindHubOf()
	if h == nil {
		return ErrNotInCall
	}
	return h.live(streamID, true)
}

// SetClipsAllowed sets whether clips of a stream are allowed on this node: the stream's owner bans
// them. A ban takes away the export (ErrClipsForbidden) and only that; the buffer and going back go
// on. It does not stop a modified client from recording the screen.
func (m *CallManager) SetClipsAllowed(streamID string, allowed bool) {
	if h := m.rewindHubOf(); h != nil {
		h.setAllowed(streamID, allowed)
	}
}

// SetRewindEnabled switches going back in a stream on or off. Off: nothing is kept, the periodic key
// pictures our own encoder makes for the buffer stop, and a viewer of the replay is back on the live
// stream (ErrRewindOff for going back and for a clip). On: the buffer starts empty.
func (m *CallManager) SetRewindEnabled(streamID string, enabled bool) {
	if h := m.rewindHubOf(); h != nil {
		h.setEnabled(streamID, enabled)
	}
}

// ExportClip cuts the last seconds (1 to 30) of a watched stream into an MP4 file with its picture
// and sound (not the voices of the call). The caller sends the file the usual way and removes it.
func (m *CallManager) ExportClip(streamID string, last time.Duration) (Clip, error) {
	h := m.rewindHubOf()
	if h == nil {
		return Clip{}, ErrNotInCall
	}
	return h.export(streamID, last)
}

// SetClipGate puts the room's switch "clips" on the export: it is asked at every export, and a false answer
// refuses it with ErrClipsForbidden before the buffer is read. The buffer and going back are not touched by it.
// nil takes the gate off. A ban of a stream's own (SetClipsAllowed) holds as well.
func (m *CallManager) SetClipGate(gate func() bool) {
	m.mu.Lock()
	m.rewindCfg.gate = gate
	room := m.activeRoom
	m.mu.Unlock()
	if room != nil && room.rewind != nil {
		room.rewind.mu.Lock()
		room.rewind.gate = gate
		room.rewind.mu.Unlock()
	}
}

// SetRewindBudget sets the bytes the buffers of all watched streams may hold together (the default
// is 200 MB); the streams share it.
func (m *CallManager) SetRewindBudget(n int) {
	m.mu.Lock()
	m.rewindCfg.budget = n
	room := m.activeRoom
	m.mu.Unlock()
	if room != nil {
		h := room.rewind
		h.mu.Lock()
		h.budget = n
		h.rebalanceLocked()
		if len(h.streams) > 0 {
			applyRewindMemoryLimit(n)
		}
		h.mu.Unlock()
	}
}

// SetClipMaxBytes sets the largest clip, picture and sound together.
func (m *CallManager) SetClipMaxBytes(n int) {
	m.mu.Lock()
	m.rewindCfg.clipMax = n
	room := m.activeRoom
	m.mu.Unlock()
	if room != nil {
		room.rewind.mu.Lock()
		room.rewind.clipMax = n
		room.rewind.mu.Unlock()
	}
}

// SetClipDir sets the folder clips are written to (the default is a folder in the temporary one).
func (m *CallManager) SetClipDir(dir string) {
	m.mu.Lock()
	m.rewindCfg.clipDir = dir
	room := m.activeRoom
	m.mu.Unlock()
	if room != nil {
		room.rewind.mu.Lock()
		room.rewind.clipDir = dir
		room.rewind.mu.Unlock()
	}
}

// ClipDir is the folder clips are written to: the node only reads and sends files that are inside it.
func (m *CallManager) ClipDir() string { return m.clipDir() }

func (m *CallManager) clipDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rewindCfg.clipDir
}

// clipKeyframesLocked asks our own encoder for a key picture about every ten seconds for each of
// our streams that somebody watches and that are buffered: a viewer's buffer starts again
// from key pictures, and the encoders make one only on request. The interval counts from the last key
// picture of any kind (keyframeServed), so a viewer's request moves the next periodic one. While the
// rate control cuts it waits, for thirty seconds at most. The intervals of keyframe serving
// that exist are kept: never two within keyframeServeInterval.
func (m *CallManager) clipKeyframesLocked(room *ActiveRoomState, now time.Time) {
	if room.rewind == nil {
		return
	}
	for id, ann := range room.localStreams {
		if !room.rewind.isEnabled(id) {
			continue // not buffered
		}
		sm, ok := room.StreamEngine.GetStreamManifest(id)
		if !ok || len(sm.DistributionTree[m.selfID]) == 0 {
			continue // nobody watches: no buffer to feed
		}
		if ask, owed := room.keyframeOwed[id]; owed && now.Sub(ask.first) < keyframeGatherMax {
			continue // a request is on its way to be served: that picture is the buffer's too
		}
		if all, _ := m.keyframesMadeLocked(room, id, now); all >= keyframesPerMinute-1 {
			continue // one of the minute is left for a newcomer
		}
		since := now.Sub(room.keyframeServed[id])
		if since < clipKeyframeInterval || since < keyframeServeInterval {
			continue
		}
		if since < clipKeyframeMaxGap && m.rateCutLocked(room) {
			continue // the rate control is cutting: a key picture is a burst, it waits
		}
		m.logger.Info("Stream event", "event", "keyframe", "reason", keyframeForRewind, "stream", id)
		m.countKeyAsk(keyframeForRewind)
		m.noteKeyframeLocked(room, id, now, false)
		role := captureRole(ann.MediaType)
		br, enc := room.Bridge, m.encoders[role]
		m.later(func() {
			switch {
			case enc != nil:
				enc.RequestKeyframe()
			case br != nil:
				_ = br.RequestKeyframe(role) // the bridge logs a failure
			}
		})
	}
}

// rateCutLocked reports whether the send rate control is cutting: it just did (state backoff), or the rate it
// gives the encoders is under clipCutShare of what their presets ask for. m.mu must be held.
func (m *CallManager) rateCutLocked(room *ActiveRoomState) bool {
	if room.sendRate.state == stateBackoff {
		return true
	}
	kbps, preset := m.sendRateLocked(room)
	return preset > 0 && float64(kbps) < clipCutShare*float64(preset)
}

func windowOf(w rewind.Window) RewindWindow {
	return RewindWindow{Span: w.Span, Bytes: w.Bytes, Budget: w.Budget, Groups: w.Groups}
}
