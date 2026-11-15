package call

import (
	"context"
	"encoding/binary"
	"errors"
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

// Going back in a stream and clips (MSG-REWIND-1a). The node keeps, per watched stream, a ring of
// the RTP packets it received (rewind.Ring, bounded by bytes). Going back plays them again on the
// stream's own playback tracks, paced as they arrived; the live stream meanwhile goes only to the
// ring. A clip is cut from the ring into an MP4. Nothing here decodes: the webview still does, from
// the same packets.

// Errors of going back in a stream and of clips.
var (
	// ErrNoWindow means nothing is kept of the stream: it was not received, or clips are banned.
	ErrNoWindow = errors.New("call: nothing is kept of that stream to go back to")
	// ErrClipsForbidden means the stream's owner banned clips: no copy is kept and none is given.
	ErrClipsForbidden = errors.New("call: clips of this stream are not allowed")
	// ErrRewindOff means going back is switched off for the stream: nothing is kept.
	ErrRewindOff = errors.New("call: going back is switched off for that stream")
	// ErrClipLength means the length asked for is not allowed (a clip is 1 to 30 seconds).
	ErrClipLength = errors.New("call: that length is not allowed (a clip is 1 to 30 seconds)")
)

const (
	// MaxClipSeconds is the longest clip.
	MaxClipSeconds = 30
	// DefaultClipMaxBytes bounds a clip's size (picture and sound): 30 s of 4K60 is about 130 MB.
	DefaultClipMaxBytes = 160 << 20
	// clipKeyframeInterval is how often the source asks its own encoder for a key picture while
	// clips are allowed and somebody watches: the buffer starts again from key pictures.
	clipKeyframeInterval = 2 * time.Second
	// clipKeep is how long an exported clip file stays before the next export removes it.
	clipKeep = time.Hour
)

// rewindSink is where the replay goes: the playback tracks of the media bridge.
type rewindSink interface {
	PushRemoteVideo(pkt *media.MediaPacket) error
	PushRemoteStreamAudio(pkt *media.MediaPacket) error
	// Rebase makes the stream's tracks take the next packet as a new start: sequence numbers and
	// timestamps carry on from where they were.
	Rebase(streamID string)
}

// RewindStatus is what a viewer's UI shows of a stream's buffer.
type RewindStatus struct {
	Window  rewind.Window
	Rewound bool          // the tracks play from the buffer
	Behind  time.Duration // how far behind live they are
	Short   bool          // the window was shorter than what was asked
	Allowed bool          // clips are allowed
	Enabled bool          // going back is on
}

// Clip is a clip written to a file.
type Clip struct {
	Path string
	Info rewind.ClipInfo
}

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
	forbidden   map[string]bool
	shut        bool
}

func newRewindHub(now func() time.Time, cfg rewindConfig) *rewindHub {
	return &rewindHub{now: now, budget: cfg.budget, clipMax: cfg.clipMax, clipDir: cfg.clipDir,
		streams: map[string]*rewindStream{}, forbidden: map[string]bool{}}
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
func (h *rewindHub) packet(kind rewind.Kind, p *media.MediaPacket) (live bool, sink rewindSink) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.shut {
		return false, nil
	}
	if h.forbidden[p.StreamID] {
		return true, h.sink
	}
	s := h.streamLocked(p.StreamID, p.Broadcaster)
	if s == nil {
		return true, h.sink
	}
	s.ring.Append(kind, p.Payload, h.now())
	return !s.rewound, h.sink
}

func (h *rewindHub) state(id string) RewindStatus {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := RewindStatus{Allowed: !h.forbidden[id]}
	if s := h.streams[id]; s != nil {
		st.Window = s.ring.Window(h.now())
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
	if h.forbidden[id] {
		h.mu.Unlock()
		return RewindStatus{}, ErrClipsForbidden
	}
	s := h.streams[id]
	if s == nil || h.sink == nil {
		h.mu.Unlock()
		return RewindStatus{}, ErrNoWindow
	}
	now := h.now()
	cur, actual, short := s.ring.SeekBefore(back, now)
	if cur == nil {
		h.mu.Unlock()
		return RewindStatus{}, ErrNoWindow
	}
	if s.cancel != nil {
		s.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.cancel, s.rewound, s.behind = cancel, true, actual
	st := RewindStatus{Window: s.ring.Window(now), Rewound: true, Behind: actual, Short: short, Allowed: true}
	sink, from := h.sink, s.broadcaster
	h.mu.Unlock()
	go h.replay(ctx, id, from, cur, sink)
	return st, nil
}

// replay plays a cursor's packets on the stream's tracks at the pace they arrived, renumbering the
// sequence (the stream the viewer saw may have holes; the decoder must not see them as loss). It
// follows the ring to its end and goes on as new packets come, so it stays the same time behind
// live; when the ring drops what it was reading, it goes back to live.
func (h *rewindHub) replay(ctx context.Context, id string, from types.PeerID, cur *rewind.Cursor, sink rewindSink) {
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

// setAllowed bans or allows clips of a stream. A ban drops what was kept and brings a viewer of the
// replay back to live; a stream that was banned starts with an empty ring when it is allowed again.
func (h *rewindHub) setAllowed(id string, allowed bool) {
	h.mu.Lock()
	if allowed {
		delete(h.forbidden, id)
		h.mu.Unlock()
		return
	}
	h.forbidden[id] = true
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

func (h *rewindHub) isAllowed(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.forbidden[id]
}

// reset forgets everything, as when the call's media key changes: what was received under the old
// key is not kept, and a viewer of the replay is back on the live stream.
func (h *rewindHub) reset() (rewound []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id := range h.streams {
		if h.dropStreamLocked(id) {
			rewound = append(rewound, id)
		}
	}
	return rewound
}

// backOnLive tells the tracks and the source that streams that were replayed are live again.
func (h *rewindHub) backOnLive(rewound []string) {
	h.mu.Lock()
	sink, ask := h.sink, h.askKeyframe
	h.mu.Unlock()
	for _, id := range rewound {
		if sink != nil {
			sink.Rebase(id)
		}
		if ask != nil {
			ask(id)
		}
	}
}

// close ends the hub with the room.
func (h *rewindHub) close() {
	h.mu.Lock()
	h.shut = true
	for id := range h.streams {
		h.dropStreamLocked(id)
	}
	h.sink = nil
	h.mu.Unlock()
}

// export cuts the last last seconds into an MP4 file.
func (h *rewindHub) export(id string, last time.Duration) (Clip, error) {
	h.mu.Lock()
	if h.forbidden[id] {
		h.mu.Unlock()
		return Clip{}, ErrClipsForbidden // checked before anything is read, not only in the UI
	}
	if last < time.Second || last > MaxClipSeconds*time.Second {
		h.mu.Unlock()
		return Clip{}, ErrClipLength
	}
	s := h.streams[id]
	if s == nil || h.shut {
		h.mu.Unlock()
		return Clip{}, ErrNoWindow
	}
	cur, _, ok := s.ring.SeekAfter(last, h.now())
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
	info, err := rewind.WriteClip(cur, f, rewind.ClipLimits{MaxBytes: limit, MaxDuration: last})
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
	return Clip{Path: f.Name(), Info: info}, nil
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
// them. While banned, nothing is kept of the stream, no clip is given, and our own encoder is not
// asked for the key pictures a buffer needs. It does not stop a modified client from recording.
func (m *CallManager) SetClipsAllowed(streamID string, allowed bool) {
	if h := m.rewindHubOf(); h != nil {
		h.setAllowed(streamID, allowed)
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

func (m *CallManager) clipDir() string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.rewindCfg.clipDir
}

// mediaKeyChangedLocked drops the buffers when the call's media key changes.
func (m *CallManager) mediaKeyChangedLocked(room *ActiveRoomState) {
	if h := room.rewind; h != nil {
		// the rings go now; telling the tracks and asking the source (which locks the manager) after
		if rewound := h.reset(); len(rewound) > 0 {
			m.later(func() { h.backOnLive(rewound) })
		}
	}
}

// clipKeyframesLocked asks our own encoder for a key picture about every two seconds for each of
// our streams that somebody watches and whose clips are allowed: a viewer's buffer starts again
// from key pictures, and the encoders make one only on request. The intervals of keyframe serving
// that exist are kept: never two within keyframeServeInterval.
func (m *CallManager) clipKeyframesLocked(room *ActiveRoomState, now time.Time) {
	if room.rewind == nil {
		return
	}
	for id, ann := range room.localStreams {
		if !room.rewind.isAllowed(id) {
			continue
		}
		sm, ok := room.StreamEngine.GetStreamManifest(id)
		if !ok || len(sm.DistributionTree[m.selfID]) == 0 {
			continue // nobody watches: no buffer to feed
		}
		if now.Sub(room.clipKeyframe[id]) < clipKeyframeInterval || now.Sub(room.keyframeServed[id]) < keyframeServeInterval {
			continue
		}
		room.clipKeyframe[id] = now
		room.keyframeServed[id] = now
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

// SetRewindEnabled switches going back in a stream on or off (stub).
func (m *CallManager) SetRewindEnabled(streamID string, enabled bool) {}
