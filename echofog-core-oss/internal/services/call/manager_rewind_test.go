//go:build !android && !ios

package call

import (
	"bytes"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	mp4codecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
	"github.com/echofog/echofog-core/internal/services/call/media"
	"github.com/echofog/echofog-core/internal/services/call/rewind"
	"github.com/echofog/echofog-core/internal/services/call/tree"
	"github.com/echofog/echofog-core/pkg/api/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A rwViewer node keeps what it receives of a stream, plays it back from the ring when asked, and can
// cut a clip. These tests drive the node's media consumer directly with real RTP/H.264 units and a
// clock they control, and watch the playback tracks through a fake sink.

var (
	rwSPS = []byte{0x67, 0x64, 0x00, 0x28, 0xac, 0xd9, 0x40, 0x78, 0x02, 0x27, 0xe5, 0xc0, 0x44, 0x00, 0x00, 0x03, 0x00, 0x04, 0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc6, 0x58}
	rwPPS = []byte{0x68, 0xeb, 0xe3, 0xcb, 0x22, 0xc0}
)

func rwRTP(pt byte, seq uint16, ts uint32, marker bool, payload []byte) []byte {
	b := make([]byte, 12+len(payload))
	b[0] = 0x80
	b[1] = pt
	if marker {
		b[1] |= 0x80
	}
	binary.BigEndian.PutUint16(b[2:], seq)
	binary.BigEndian.PutUint32(b[4:], ts)
	binary.BigEndian.PutUint32(b[8:], 0x01020304)
	copy(b[12:], payload)
	return b
}

// rwClock is the manager's clock in these tests.
type rwClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *rwClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *rwClock) advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

// rwSink records what reaches the playback tracks.
type rwSink struct {
	mu       sync.Mutex
	video    []*media.MediaPacket
	audio    []*media.MediaPacket
	rebases  []string
	rebaseAt []int // how many video packets had been pushed when each rebase came
}

func (s *rwSink) PushRemoteVideo(p *media.MediaPacket) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.video = append(s.video, p)
	return nil
}

func (s *rwSink) PushRemoteStreamAudio(p *media.MediaPacket) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audio = append(s.audio, p)
	return nil
}

func (s *rwSink) Rebase(streamID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rebases = append(s.rebases, streamID)
	s.rebaseAt = append(s.rebaseAt, len(s.video))
}

func (s *rwSink) counts() (video, audio, rebases int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.video), len(s.audio), len(s.rebases)
}

// replayed is how many video packets came after the first rebase: the replay.
func (s *rwSink) replayed() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.rebaseAt) == 0 {
		return 0
	}
	return len(s.video) - s.rebaseAt[0]
}

func (s *rwSink) firstNAL() byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.video) == 0 {
		return 0
	}
	return s.video[0].Payload[12] & 0x1F
}

// rwViewer is a node in a room of its own with a clock and a recording sink.
type rwViewer struct {
	cm    *CallManager
	room  *ActiveRoomState
	clock *rwClock
	sink  *rwSink
	from  types.PeerID
	vseq  uint16
	aseq  uint16
	frame int
}

func newRwViewer(t *testing.T) *rwViewer {
	t.Helper()
	m := newMesh()
	nodes, _ := newRoom(t, m, 1)
	cm := nodes[0].cm
	clk := &rwClock{t: time.Unix(1_800_000_000, 0)}
	cm.now = clk.now
	v := &rwViewer{cm: cm, clock: clk, sink: &rwSink{}, from: types.PeerID{9}}
	cm.mu.Lock()
	v.room = cm.activeRoom
	require.NotNil(t, v.room.rewind)
	v.room.rewind.sink = v.sink
	cm.mu.Unlock()
	t.Cleanup(func() { _ = cm.LeaveRoom() })
	return v
}

// send delivers d of the stream at 30 fps, a key picture every gop frames, 20 ms Opus beside it.
func (v *rwViewer) send(streamID string, d time.Duration, gop int) {
	const fps = 30
	for i := 0; i < int(d.Seconds()*fps); i++ {
		key := v.frame%gop == 0
		ts := uint32(v.frame) * (90000 / fps)
		var nals [][]byte
		if key && v.frame == 0 { // parameter sets come once, with the first key picture
			nals = append(nals, rwSPS, rwPPS)
		}
		body := make([]byte, 800)
		if key {
			body[0] = 0x65
		} else {
			body[0] = 0x41
		}
		nals = append(nals, body)
		for k, n := range nals {
			v.cm.OnLocalVideo(&media.MediaPacket{Kind: media.FrameVideo, StreamID: streamID, Broadcaster: v.from,
				Payload: rwRTP(96, v.vseq, ts, k == len(nals)-1, n)})
			v.vseq++
		}
		for k := 0; k < 2; k++ { // 33 ms of sound
			v.cm.OnLocalVideo(&media.MediaPacket{Kind: media.FrameStreamAudio, StreamID: streamID, Broadcaster: v.from,
				Payload: rwRTP(111, v.aseq, uint32(v.aseq)*960, false, make([]byte, 60))})
			v.aseq++
		}
		v.frame++
		v.clock.advance(time.Second / fps)
	}
}

func TestRewind_ViewerKeepsWhatItReceives(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 20*time.Second, 60)
	st := v.cm.RewindState("s")
	assert.InDelta(t, 20, st.Window.Span.Seconds(), 2.1)
	assert.Positive(t, st.Window.Bytes)
	assert.False(t, st.Rewound)
	assert.True(t, st.Allowed)
	live, _, _ := v.sink.counts()
	assert.Positive(t, live, "while live, the stream still plays")
}

// Going back plays from the newest key picture before the target, with its parameter sets, and the
// live stream stops reaching the tracks while it plays.
func TestRewind_PlaysFromTheRingAndStopsTheLiveFeed(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 25*time.Second, 60) // a key picture every 2 s
	live0, _, _ := v.sink.counts()

	st, err := v.cm.RewindStream("s", 10*time.Second+300*time.Millisecond)
	require.NoError(t, err)
	assert.True(t, st.Rewound)
	assert.GreaterOrEqual(t, st.Behind, 10*time.Second+300*time.Millisecond)
	assert.LessOrEqual(t, st.Behind, 12*time.Second+350*time.Millisecond, "the nearest key picture before the target, one group at most")
	require.Eventually(t, func() bool { _, _, r := v.sink.counts(); return r >= 1 }, 2*time.Second, 5*time.Millisecond)
	require.Eventually(t, func() bool { n, _, _ := v.sink.counts(); return n > live0+20 }, 5*time.Second, 10*time.Millisecond, "the replay reaches the track")
	assert.EqualValues(t, 7, v.sink.firstNAL()-0, "the replay starts with the parameter sets")

	before, _, _ := v.sink.counts()
	v.send("s", time.Second, 60) // live packets arrive; they only go to the ring now
	time.Sleep(100 * time.Millisecond)
	after, _, _ := v.sink.counts()
	// what came since is the replay at its own pace, not the second of live frames (30 pictures at once)
	assert.Less(t, after-before, 30, "the live feed does not reach the tracks while rewound")
	assert.True(t, v.cm.RewindState("s").Rewound)
}

// The replay keeps the sequence numbers of its packets continuous, and the sound plays with it.
func TestRewind_ReplaySequenceIsContinuousAndHasSound(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 12*time.Second, 60)
	_, err := v.cm.RewindStream("s", 5*time.Second)
	require.NoError(t, err)
	require.Eventually(t, func() bool { return v.sink.replayed() > 100 }, 5*time.Second, 10*time.Millisecond)
	v.sink.mu.Lock()
	defer v.sink.mu.Unlock()
	start := v.sink.rebaseAt[0] // the replay begins at the first rebase
	require.Greater(t, len(v.sink.video)-start, 100)
	for i := start + 1; i < len(v.sink.video); i++ {
		prev := binary.BigEndian.Uint16(v.sink.video[i-1].Payload[2:])
		cur := binary.BigEndian.Uint16(v.sink.video[i].Payload[2:])
		require.EqualValues(t, prev+1, cur, "packet %d of the replay", i-start)
	}
}

// Back to live: the feed resumes, the slot is rebased, and a key picture is asked for.
func TestRewind_ReturnToLiveRebasesAndAsksForAKeyPicture(t *testing.T) {
	v := newRwViewer(t)
	var asked []string
	var mu sync.Mutex
	v.room.rewind.askKeyframe = func(id string) { mu.Lock(); asked = append(asked, id); mu.Unlock() }
	v.send("s", 12*time.Second, 60)
	_, err := v.cm.RewindStream("s", 5*time.Second)
	require.NoError(t, err)
	require.Eventually(t, func() bool { _, _, r := v.sink.counts(); return r >= 1 }, 2*time.Second, 5*time.Millisecond)

	require.NoError(t, v.cm.ReturnToLive("s"))
	_, _, rebases := v.sink.counts()
	assert.GreaterOrEqual(t, rebases, 2, "once to start the replay, once to go back")
	mu.Lock()
	assert.Equal(t, []string{"s"}, asked)
	mu.Unlock()
	assert.False(t, v.cm.RewindState("s").Rewound)

	n0, _, _ := v.sink.counts()
	v.send("s", time.Second, 60)
	n1, _, _ := v.sink.counts()
	assert.GreaterOrEqual(t, n1-n0, 30, "the live stream plays again")
}

func TestRewind_NothingToGoBackToIsAnError(t *testing.T) {
	v := newRwViewer(t)
	_, err := v.cm.RewindStream("s", 10*time.Second)
	assert.ErrorIs(t, err, ErrNoWindow)
	assert.ErrorIs(t, v.cm.ReturnToLive("s"), ErrNoWindow)
}

// The window is shorter than asked: the answer says how far back it really is.
func TestRewind_WindowShorterThanAskedIsReported(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 6*time.Second, 60)
	st, err := v.cm.RewindStream("s", 30*time.Second)
	require.NoError(t, err)
	assert.True(t, st.Short)
	assert.Less(t, st.Behind, 8*time.Second)
}

// The two switches are apart. The ban on clips takes away the export and only that: the buffer goes
// on, going back works, and when the ban is lifted what was kept is there to cut.
func TestRewind_BanOnClipsOnlyStopsTheExport(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipDir(t.TempDir())
	v.send("s", 12*time.Second, 60)
	before := v.cm.RewindState("s").Window.Bytes
	require.Positive(t, before)

	v.cm.SetClipsAllowed("s", false)
	st := v.cm.RewindState("s")
	assert.False(t, st.Allowed)
	assert.True(t, st.Enabled, "going back is on")
	assert.Equal(t, before, st.Window.Bytes, "the ban drops nothing")
	_, err := v.cm.ExportClip("s", 10*time.Second)
	assert.ErrorIs(t, err, ErrClipsForbidden)

	_, err = v.cm.RewindStream("s", 5*time.Second)
	assert.NoError(t, err, "a ban on clips does not stop a viewer from going back")
	require.NoError(t, v.cm.ReturnToLive("s"))

	v.send("s", 5*time.Second, 60)
	assert.Greater(t, v.cm.RewindState("s").Window.Bytes, before, "the buffer grows during the ban")
	_, err = v.cm.ExportClip("s", 10*time.Second)
	assert.ErrorIs(t, err, ErrClipsForbidden)

	v.cm.SetClipsAllowed("s", true)
	clip, err := v.cm.ExportClip("s", 15*time.Second)
	require.NoError(t, err, "lifting the ban gives back the access to what was kept")
	assert.Greater(t, clip.Info.Duration, 10*time.Second, "the clip reaches back into the time of the ban")
}

// A refused export is refused before anything is read: the ban is checked in the core, not the UI.
func TestRewind_BanIsCheckedBeforeTheRingIsTouched(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipsAllowed("never-seen", false)
	_, err := v.cm.ExportClip("never-seen", 10*time.Second)
	assert.ErrorIs(t, err, ErrClipsForbidden, "even for a stream with no buffer the answer is the ban, not an empty window")
}

// "Going back off" is the other switch: no buffer, no key pictures asked for, a viewer of the replay
// is back on the live stream, and turning it on again starts empty.
func TestRewind_RewindOffStopsTheBuffer(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 12*time.Second, 60)
	_, err := v.cm.RewindStream("s", 5*time.Second)
	require.NoError(t, err)

	v.cm.SetRewindEnabled("s", false)
	st := v.cm.RewindState("s")
	assert.False(t, st.Enabled)
	assert.False(t, st.Rewound, "back on the live stream")
	assert.Zero(t, st.Window.Bytes)
	_, err = v.cm.RewindStream("s", 5*time.Second)
	assert.ErrorIs(t, err, ErrRewindOff)
	_, err = v.cm.ExportClip("s", 10*time.Second)
	assert.ErrorIs(t, err, ErrRewindOff)

	n0, _, _ := v.sink.counts()
	v.send("s", 3*time.Second, 60)
	n1, _, _ := v.sink.counts()
	assert.GreaterOrEqual(t, n1-n0, 60, "the live stream plays")
	assert.Zero(t, v.cm.RewindState("s").Window.Bytes, "nothing is kept")

	v.cm.SetRewindEnabled("s", true)
	assert.Zero(t, v.cm.RewindState("s").Window.Bytes, "it starts empty")
	v.send("s", 6*time.Second, 60)
	assert.Positive(t, v.cm.RewindState("s").Window.Bytes)
}

// The clip is a real MP4, of the length asked or less, in a file only this user reads.
func TestRewind_ExportClipWritesAnMP4(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipDir(t.TempDir())
	v.send("s", 40*time.Second, 60)
	clip, err := v.cm.ExportClip("s", 30*time.Second)
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Remove(clip.Path) })
	assert.LessOrEqual(t, clip.Info.Duration, 30*time.Second+500*time.Millisecond)
	assert.Greater(t, clip.Info.Duration, 27*time.Second)
	fi, err := os.Stat(clip.Path)
	require.NoError(t, err)
	if runtime.GOOS != "windows" { // the permission bits mean nothing there
		assert.Equal(t, os.FileMode(0), fi.Mode().Perm()&0o077, "no access for others")
	}

	b, err := os.ReadFile(clip.Path)
	require.NoError(t, err)
	var p pmp4.Presentation
	require.NoError(t, p.Unmarshal(bytes.NewReader(b)))
	var hasH264, hasOpus bool
	for _, tr := range p.Tracks {
		switch tr.Codec.(type) {
		case *mp4codecs.H264:
			hasH264 = true
		case *mp4codecs.Opus:
			hasOpus = true
		}
	}
	assert.True(t, hasH264 && hasOpus)
}

func TestRewind_ExportRefusesWhatIsTooLong(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipDir(t.TempDir())
	v.send("s", 40*time.Second, 60)
	_, err := v.cm.ExportClip("s", 31*time.Second)
	assert.ErrorIs(t, err, ErrClipLength)
	_, err = v.cm.ExportClip("s", 0)
	assert.ErrorIs(t, err, ErrClipLength)
}

func TestRewind_ExportRefusesWhatIsTooLarge(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipDir(t.TempDir())
	v.cm.SetClipMaxBytes(50 << 10)
	v.send("s", 20*time.Second, 60)
	_, err := v.cm.ExportClip("s", 20*time.Second)
	assert.ErrorIs(t, err, rewind.ErrClipTooLarge)
	entries, _ := os.ReadDir(v.cm.clipDir())
	assert.Empty(t, entries, "a refused clip leaves no file")
}

// The ring goes with the stream, the call and the node.
func TestRewind_RingIsClearedOnUnwatchLeaveAndNodeStop(t *testing.T) {
	t.Run("unwatch", func(t *testing.T) {
		v := newRwViewer(t)
		v.send("s", 8*time.Second, 60)
		require.NoError(t, v.cm.UnwatchStream("s"))
		assert.Zero(t, v.cm.RewindState("s").Window.Bytes)
	})
	t.Run("node stop", func(t *testing.T) {
		v := newRwViewer(t)
		v.send("s", 8*time.Second, 60)
		hub := v.room.rewind
		v.cm.roomLifeEnded(v.room) // what the room loop does when the node stops
		assert.True(t, hub.closed())
		assert.Zero(t, v.cm.RewindState("s").Window.Bytes)
	})
	t.Run("leave", func(t *testing.T) {
		v := newRwViewer(t)
		v.send("s", 8*time.Second, 60)
		hub := v.room.rewind
		require.NoError(t, v.cm.LeaveRoom())
		assert.True(t, hub.closed(), "the hub is closed and holds nothing")
		assert.Zero(t, v.cm.RewindState("s").Window.Bytes)
	})
}

// The receiver is the judge: only as many rings as there are playback slots, and the budget is
// shared among them, so a source that announces many streams cannot grow the memory.
func TestRewind_RingsAndBudgetAreBounded(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetRewindBudget(40 << 20)
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		v.send(id, 2*time.Second, 30)
	}
	var rings int
	var sum int
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		if w := v.cm.RewindState(id).Window; w.Bytes > 0 {
			rings++
			sum += w.Budget
		}
	}
	assert.GreaterOrEqual(t, rings, 1)
	assert.LessOrEqual(t, rings, 4)
	assert.LessOrEqual(t, sum, 40<<20, "the budgets add up to the total")
}

// The source side: while clips are allowed and someone watches, our own encoder is asked for a key
// picture about every two seconds, never faster, and never when they are banned.
func TestRewind_SourceAsksItsEncoderForKeyPicturesEveryTwoSeconds(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b, w := nodes[1], nodes[0]
	clk := &rwClock{t: time.Now()}
	b.cm.now = clk.now
	enc := rwEncoder{clk: clk.now}
	b.cm.SetLocalEncoder("screen", &enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	require.NoError(t, w.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := b.cm.StreamTree("s")
		return ok && len(sm.DistributionTree[b.id]) > 0
	}, 5*time.Second, 20*time.Millisecond)

	tick := func() {
		b.cm.mu.Lock()
		b.cm.clipKeyframesLocked(b.cm.activeRoom, clk.now())
		b.cm.unlockAndFlush()
	}
	base := enc.count()
	for i := 0; i < 130; i++ { // 13 s in 100 ms steps
		tick()
		clk.advance(100 * time.Millisecond)
	}
	got := enc.count() - base
	assert.GreaterOrEqual(t, got, 5, "about one every two seconds")
	assert.LessOrEqual(t, got, 7, "never faster: 13 s hold at most 7")
	assert.GreaterOrEqual(t, enc.minGapAfter(base), 2*time.Second-10*time.Millisecond, "the periodic requests are two seconds apart")

	b.cm.SetClipsAllowed("s", false)
	base = enc.count()
	for i := 0; i < 80; i++ {
		tick()
		clk.advance(100 * time.Millisecond)
	}
	assert.GreaterOrEqual(t, enc.count()-base, 3, "a ban on clips does not stop the buffer, so the key pictures go on")

	b.cm.SetRewindEnabled("s", false)
	base = enc.count()
	for i := 0; i < 80; i++ {
		tick()
		clk.advance(100 * time.Millisecond)
	}
	assert.Equal(t, base, enc.count(), "a stream that is not buffered gets no periodic key pictures")
}

type rwEncoder struct {
	mu    sync.Mutex
	times []time.Time
	clk   func() time.Time // the manager's clock: the times are the ones the tick saw
}

func (e *rwEncoder) SetBitrate(uint64) {}
func (e *rwEncoder) RequestKeyframe() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.times = append(e.times, e.clk())
}
func (e *rwEncoder) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return len(e.times)
}

// minGapAfter is the shortest time between two requests after the first n, on the manager's clock.
func (e *rwEncoder) minGapAfter(n int) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	gap := time.Hour
	for i := max(n, 0) + 1; i < len(e.times); i++ {
		gap = min(gap, e.times[i].Sub(e.times[i-1]))
	}
	return gap
}

// The media key rotates whenever somebody joins or leaves. The packets in the buffer were decrypted
// when they arrived and the viewer got them legitimately: a rotation does not touch the window.
func TestRewind_KeyRotationDoesNotZeroTheWindow(t *testing.T) {
	v := newRwViewer(t)
	v.send("s", 12*time.Second, 60)
	before := v.cm.RewindState("s").Window
	require.Positive(t, before.Bytes)

	// a second member that has sent its key exchange key, so that the coordinator rotates
	peer := types.PeerID{7}
	kx, err := ecdh.X25519().GenerateKey(rand.Reader)
	require.NoError(t, err)
	v.cm.mu.Lock()
	v.room.ConnectedPeers[peer] = tree.PeerNodeProfile{UploadKbps: 10000}
	v.room.memberKX[peer] = kx.PublicKey().Bytes()
	epoch := v.room.keyEpoch
	v.room.rekeyAt = v.clock.now()
	v.cm.rekeyTickLocked(v.room, v.clock.now().Add(time.Second)) // the coordinator hands out a new key
	rotated := v.room.keyEpoch != epoch
	v.cm.unlockAndFlush()
	require.True(t, rotated, "the key did rotate")

	after := v.cm.RewindState("s")
	assert.Equal(t, before.Bytes, after.Window.Bytes)
	assert.Equal(t, before.Groups, after.Window.Groups)
	_, err = v.cm.RewindStream("s", 5*time.Second)
	assert.NoError(t, err, "going back works across a rotation")
}

// The periodic key picture keeps the intervals that serving key pictures has: when one was served a
// moment ago for a viewer, the periodic one waits, though its own two seconds are up.
func TestRewind_PeriodicKeyPictureKeepsTheServeInterval(t *testing.T) {
	m := newMesh()
	nodes, _ := newRoom(t, m, 2)
	b, w := nodes[1], nodes[0]
	clk := &rwClock{t: time.Now()}
	b.cm.now = clk.now
	enc := rwEncoder{clk: clk.now}
	b.cm.SetLocalEncoder("screen", &enc)
	q, _ := tree.QualityByID("1080p60")
	require.NoError(t, b.cm.StartStream("s", "screen", q))
	require.NoError(t, w.cm.WatchStream("s"))
	require.Eventually(t, func() bool {
		sm, ok := b.cm.StreamTree("s")
		return ok && len(sm.DistributionTree[b.id]) > 0
	}, 5*time.Second, 20*time.Millisecond)

	tick := func() {
		b.cm.mu.Lock()
		b.cm.clipKeyframesLocked(b.cm.activeRoom, clk.now())
		b.cm.unlockAndFlush()
	}
	clk.advance(10 * time.Second) // well past whatever the join asked for
	tick()                        // a periodic one
	n0 := enc.count()
	clk.advance(2100 * time.Millisecond)
	b.cm.mu.Lock() // a viewer's request is served now
	b.cm.handleKeyframeRequestLocked(b.cm.activeRoom, w.id, "s", clk.now())
	b.cm.unlockAndFlush()
	n1 := enc.count()
	require.Equal(t, n0+1, n1, "the viewer's request was served")
	clk.advance(500 * time.Millisecond) // the periodic one is due (2.6 s), the served one is 0.5 s old
	tick()
	assert.Equal(t, n1, enc.count(), "no second key picture inside keyframeServeInterval")
	clk.advance(600 * time.Millisecond)
	tick()
	assert.Equal(t, n1+1, enc.count(), "it goes out once the interval is over")
}

// Clip files do not stay behind a call: leaving removes the old ones (a fresh one may still be being
// sent) and a new manager removes what a run that died left.
func TestRewind_ClipFilesAreCleanedOnLeaveAndAtStart(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "clip-old.mp4")
	fresh := filepath.Join(dir, "clip-fresh.mp4")
	other := filepath.Join(dir, "notes.txt")
	for _, p := range []string{old, fresh, other} {
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
	}
	require.NoError(t, os.Chtimes(old, time.Now().Add(-10*time.Minute), time.Now().Add(-10*time.Minute)))

	v := newRwViewer(t)
	v.cm.SetClipDir(dir)
	require.NoError(t, v.cm.LeaveRoom())
	assert.NoFileExists(t, old, "a clip of an earlier call is gone")
	assert.FileExists(t, fresh, "a clip that may still be being sent stays")
	assert.FileExists(t, other, "only clip files are touched")
}

// MSG-REWIND-1b: the room's switch "clips" is a gate the app puts on the export. It is read at every export,
// by the core, before anything of the buffer is touched.
func TestRewind_TheClipGateRefusesInTheCoreAndIsReadEveryTime(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipDir(t.TempDir())
	v.send("s", 12*time.Second, 60)
	open := true
	v.cm.SetClipGate(func() bool { return open })
	if _, err := v.cm.ExportClip("s", 10*time.Second); err != nil {
		t.Fatalf("an open gate cuts the clip: %v", err)
	}
	open = false
	_, err := v.cm.ExportClip("s", 10*time.Second)
	assert.ErrorIs(t, err, ErrClipsForbidden, "the room turned clips off: the core refuses")
	_, err = v.cm.ExportClip("never-seen", 10*time.Second)
	assert.ErrorIs(t, err, ErrClipsForbidden, "the gate speaks before the buffer is looked at")
	st := v.cm.RewindState("s")
	assert.True(t, st.Enabled, "going back is not what the gate switches")
	_, err = v.cm.RewindStream("s", 5*time.Second)
	assert.NoError(t, err, "a viewer can still go back")
	open = true
	_, err = v.cm.ExportClip("s", 10*time.Second)
	assert.NoError(t, err, "the gate is read again: turning clips on gives the export back")
	v.cm.SetClipGate(nil)
	open = false
	_, err = v.cm.ExportClip("s", 10*time.Second)
	assert.NoError(t, err, "no gate, no ban from it")
}

func TestRewind_TheGateAndTheStreamsBanAreBothNeeded(t *testing.T) {
	v := newRwViewer(t)
	v.cm.SetClipDir(t.TempDir())
	v.send("s", 12*time.Second, 60)
	v.cm.SetClipGate(func() bool { return true })
	v.cm.SetClipsAllowed("s", false)
	_, err := v.cm.ExportClip("s", 10*time.Second)
	assert.ErrorIs(t, err, ErrClipsForbidden, "the stream's own ban still holds with an open gate")
}
