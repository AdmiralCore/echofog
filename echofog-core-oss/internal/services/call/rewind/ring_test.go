//go:build !android && !ios

package rewind

import (
	"encoding/binary"
	"runtime"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// synth makes the RTP packets of a stream: H.264 video at fps and a bit rate, one IDR (idrX times the
// size of a P frame) every gop, Opus audio every 20 ms. spsEvery puts SPS and PPS before every IDR;
// without it they come once, with the first one, as an encoder that sends them at start does.
type synth struct {
	fps, kbps int
	gop       time.Duration
	idrX      int
	spsEvery  bool
	ts        uint32
	seq       uint16
	frameNo   int
}

type pkt struct {
	kind Kind
	data []byte
	at   time.Time
}

func newSynth(fps, kbps int, gop time.Duration, spsEvery bool) *synth {
	return &synth{fps: fps, kbps: kbps, gop: gop, idrX: 8, spsEvery: spsEvery}
}

func rtpPacket(pt byte, seq uint16, ts uint32, marker bool, payload []byte) []byte {
	b := make([]byte, 12+len(payload))
	b[0] = 0x80
	b[1] = pt
	if marker {
		b[1] |= 0x80
	}
	binary.BigEndian.PutUint16(b[2:], seq)
	binary.BigEndian.PutUint32(b[4:], ts)
	binary.BigEndian.PutUint32(b[8:], 0xABCDEF01)
	copy(b[12:], payload)
	return b
}

var (
	testSPS = []byte{0x67, 0x64, 0x00, 0x28, 0xac, 0xd9, 0x40, 0x78, 0x02, 0x27, 0xe5, 0xc0, 0x44, 0x00, 0x00, 0x03, 0x00, 0x04, 0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc6, 0x58}
	testPPS = []byte{0x68, 0xeb, 0xe3, 0xcb, 0x22, 0xc0}
)

// frame returns the packets of the next video frame at t.
func (s *synth) frame(t time.Time) []pkt {
	perSec := s.kbps * 1000 / 8
	gopFrames := int(s.gop.Seconds() * float64(s.fps))
	isKey := s.frameNo%gopFrames == 0
	unit := perSec * gopFrames / s.fps / (gopFrames - 1 + s.idrX)
	size := unit
	if isKey {
		size = unit * s.idrX
	}
	s.ts += 90000 / uint32(s.fps)
	var out []pkt
	add := func(payload []byte, marker bool) {
		out = append(out, pkt{Video, rtpPacket(96, s.seq, s.ts, marker, payload), t})
		s.seq++
	}
	if isKey && (s.spsEvery || s.frameNo == 0) {
		add(append([]byte(nil), testSPS...), false)
		add(append([]byte(nil), testPPS...), false)
	}
	for left := size; left > 0; {
		n := min(left, 1180)
		left -= n
		body := make([]byte, n)
		if isKey {
			body[0] = 0x65
		} else {
			body[0] = 0x41
		}
		add(body, left == 0)
	}
	s.frameNo++
	return out
}

func audioPacket(t time.Time, seq uint16) pkt {
	return pkt{Audio, rtpPacket(111, seq, uint32(seq)*960, false, make([]byte, 80)), t}
}

// feed runs a stream of d into r on a virtual clock and returns the clock at the end.
func feed(r *Ring, s *synth, start time.Time, d time.Duration) time.Time {
	step := time.Second / time.Duration(s.fps)
	nextAudio, aseq := start, uint16(0)
	t := start
	for t.Sub(start) < d {
		for ; !nextAudio.After(t); nextAudio = nextAudio.Add(20 * time.Millisecond) {
			a := audioPacket(nextAudio, aseq)
			aseq++
			r.Append(Audio, a.data, a.at)
		}
		for _, p := range s.frame(t) {
			r.Append(Video, p.data, p.at)
		}
		t = t.Add(step)
	}
	return t
}

func nalTypeOf(p []byte) byte { return p[12] & 0x1F }

func TestIsKeyStart(t *testing.T) {
	cases := []struct {
		name string
		p    []byte
		want bool
	}{
		{"idr", []byte{0x65, 1, 2}, true},
		{"sps", []byte{0x67, 1, 2}, true},
		{"p slice", []byte{0x41, 1, 2}, false},
		{"stap-a with sps", []byte{24, 0, 3, 0x67, 1, 2, 0, 2, 0x68, 9}, true},
		{"stap-a with p only", []byte{24, 0, 3, 0x41, 1, 2}, false},
		{"stap-a truncated", []byte{24, 0, 90, 0x41}, false},
		{"fu-a idr start", []byte{28, 0x85, 1}, true},
		{"fu-a idr middle", []byte{28, 0x05, 1}, false},
		{"fu-a p start", []byte{28, 0x81, 1}, false},
		{"short", []byte{0x65}, false},
		{"empty", nil, false},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, IsKeyStart(c.p), c.name)
	}
}

// A rewind that does not land on a key frame starts at the newest one before it.
func TestSeekBeforeGoesBackToAKeyFrame(t *testing.T) {
	r := NewRing(64 << 20)
	s := newSynth(60, 12000, 2*time.Second, true)
	start := time.Unix(1_800_000_000, 0)
	now := feed(r, s, start, 40*time.Second)
	for _, back := range []time.Duration{10*time.Second + 300*time.Millisecond, 29*time.Second + 700*time.Millisecond} {
		c, actual, short := r.SeekBefore(back, now)
		require.NotNil(t, c)
		assert.False(t, short)
		assert.GreaterOrEqual(t, actual, back, "never later than asked")
		assert.LessOrEqual(t, actual, back+2*time.Second+50*time.Millisecond, "within one group before the target")
		var first []byte
		for {
			p, k, _, ok := c.Next(nil)
			require.True(t, ok)
			if k == Video {
				first = p
				break
			}
		}
		assert.EqualValues(t, 7, nalTypeOf(first), "the replay starts at the parameter sets of a key picture")
	}
}

// A clip is at most as long as asked: it starts at the first key frame after the cut.
func TestSeekAfterNeverExceedsTheAskedLength(t *testing.T) {
	r := NewRing(64 << 20)
	s := newSynth(60, 12000, 2*time.Second, true)
	start := time.Unix(1_800_000_000, 0)
	now := feed(r, s, start, 40*time.Second)
	for _, last := range []time.Duration{30 * time.Second, 10*time.Second + 300*time.Millisecond, 5 * time.Second} {
		c, actual, ok := r.SeekAfter(last, now)
		require.True(t, ok)
		require.NotNil(t, c)
		assert.LessOrEqual(t, actual, last, "a clip of %v is not longer", last)
		assert.Greater(t, actual, last-2*time.Second-50*time.Millisecond)
	}
}

// Without a key frame group yet there is nothing to play.
func TestSeekOnAnEmptyRing(t *testing.T) {
	r := NewRing(1 << 20)
	c, _, short := r.SeekBefore(10*time.Second, time.Now())
	assert.Nil(t, c)
	assert.True(t, short)
	c, _, ok := r.SeekAfter(10*time.Second, time.Now())
	assert.Nil(t, c)
	assert.False(t, ok)
}

// Audio and video of the replay keep the spacing they arrived with.
func TestReplayKeepsTheArrivalSpacing(t *testing.T) {
	r := NewRing(64 << 20)
	s := newSynth(60, 12000, 2*time.Second, true)
	start := time.Unix(1_800_000_000, 0)
	now := feed(r, s, start, 12*time.Second)
	c, _, _ := r.SeekBefore(5*time.Second, now)
	require.NotNil(t, c)
	var lastV, lastA time.Time
	var worst time.Duration
	for {
		_, k, at, ok := c.Next(nil)
		if !ok {
			break
		}
		if k == Video {
			lastV = at
		} else {
			lastA = at
		}
		if !lastV.IsZero() && !lastA.IsZero() {
			worst = max(worst, lastV.Sub(lastA).Abs())
		}
	}
	assert.LessOrEqual(t, worst, 100*time.Millisecond)
}

// An encoder that sends SPS and PPS once, with the first key frame, leaves the later groups without
// them: the ring writes the cached ones before the IDR, or a decoder started there shows nothing.
func TestParameterSetsAreWrittenAtTheStartOfAGroup(t *testing.T) {
	r := NewRing(64 << 20)
	s := newSynth(60, 12000, 2*time.Second, false) // SPS/PPS only before the first IDR
	start := time.Unix(1_800_000_000, 0)
	now := feed(r, s, start, 30*time.Second)
	c, actual, _ := r.SeekBefore(10*time.Second, now)
	require.NotNil(t, c)
	require.Greater(t, actual, 9*time.Second)
	var types []byte
	for len(types) < 3 {
		p, k, _, ok := c.Next(nil)
		require.True(t, ok)
		if k == Video {
			types = append(types, nalTypeOf(p))
		}
	}
	assert.Equal(t, []byte{7, 8, 5}, types, "SPS, PPS, then the IDR")
}

// A source that never sent parameter sets gives nothing to prepend: the group is still kept.
func TestGroupWithoutAnyParameterSetsIsKept(t *testing.T) {
	r := NewRing(8 << 20)
	at := time.Unix(1_800_000_000, 0)
	r.Append(Video, rtpPacket(96, 1, 1000, false, []byte{0x65, 1, 2, 3}), at)
	r.Append(Video, rtpPacket(96, 2, 1000, true, []byte{0x65, 4, 5, 6}), at)
	r.Append(Video, rtpPacket(96, 3, 4000, true, []byte{0x41, 4, 5, 6}), at.Add(33*time.Millisecond))
	c, _, _ := r.SeekBefore(0, at.Add(time.Second))
	require.NotNil(t, c)
	p, _, _, ok := c.Next(nil)
	require.True(t, ok)
	assert.EqualValues(t, 5, nalTypeOf(p))
}

func TestWindowIsWhatIsHeld(t *testing.T) {
	r := NewRing(64 << 20)
	s := newSynth(60, 12000, 2*time.Second, true)
	start := time.Unix(1_800_000_000, 0)
	now := feed(r, s, start, 20*time.Second)
	w := r.Window(now)
	assert.InDelta(t, 20, w.Span.Seconds(), 2.1, "the window reaches back to the oldest group")
	assert.Positive(t, w.Bytes)
	assert.Equal(t, 64<<20, w.Budget)
	assert.Greater(t, w.Groups, 5)
}

// A budget smaller than the stream needs shortens the window, and the window says so.
func TestWindowShrinksWithTheBudget(t *testing.T) {
	r := NewRing(24 << 20) // 24 MB: about 5 s at 35 Mbit/s
	s := newSynth(60, 35000, 2*time.Second, true)
	start := time.Unix(1_800_000_000, 0)
	now := feed(r, s, start, 30*time.Second)
	w := r.Window(now)
	assert.Less(t, w.Span, 10*time.Second)
	assert.LessOrEqual(t, w.Bytes, 24<<20+12<<20, "the newest group is kept whole, a little over is allowed")
	_, actual, short := r.SeekBefore(30*time.Second, now)
	assert.True(t, short, "30 s were asked and the window is shorter")
	assert.Less(t, actual, 30*time.Second)
}

func TestSetBudgetEvictsAtOnce(t *testing.T) {
	r := NewRing(64 << 20)
	s := newSynth(60, 12000, 2*time.Second, true)
	start := time.Unix(1_800_000_000, 0)
	now := feed(r, s, start, 30*time.Second)
	before := r.Window(now)
	r.SetBudget(before.Bytes / 3)
	after := r.Window(now)
	assert.Less(t, after.Bytes, before.Bytes/2)
	assert.Less(t, after.Span, before.Span)
}

// The receiver is the judge: a source that makes a key frame of every frame cannot multiply the
// groups, only shorten what they hold. Groups are at least MinGroup long.
func TestKeyFrameStormDoesNotMultiplyGroups(t *testing.T) {
	r := NewRing(64 << 20)
	start := time.Unix(1_800_000_000, 0)
	var ts uint32
	for i := 0; i < 600; i++ { // ten seconds of IDRs at 60 per second
		ts += 1500
		now := start.Add(time.Duration(i) * time.Second / 60)
		r.Append(Video, rtpPacket(96, uint16(i), ts, true, []byte{0x65, 1, 2, 3}), now)
	}
	w := r.Window(start.Add(10 * time.Second))
	assert.LessOrEqual(t, w.Groups, int(10*time.Second/DefaultMinGroup)+1)
}

func TestHostilePacketsAreDropped(t *testing.T) {
	r := NewRing(1 << 20)
	at := time.Unix(1_800_000_000, 0)
	r.Append(Video, rtpPacket(96, 1, 1, true, []byte{0x65, 1}), at)
	before := r.Window(at).Bytes
	for _, b := range [][]byte{nil, {1, 2, 3}, make([]byte, MaxPacket+1), {0x40, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13}} { // short, junk, too big, wrong RTP version
		r.Append(Video, b, at)
		r.Append(Audio, b, at)
	}
	assert.Equal(t, before, r.Window(at).Bytes)
}

func TestResetEmptiesTheRing(t *testing.T) {
	r := NewRing(64 << 20)
	s := newSynth(60, 12000, 2*time.Second, true)
	now := feed(r, s, time.Unix(1_800_000_000, 0), 10*time.Second)
	r.Reset()
	assert.Equal(t, Window{Budget: 64 << 20}, r.Window(now))
	c, _, _ := r.SeekBefore(0, now)
	assert.Nil(t, c)
}

// An hour of 4K60 and of 1080p60 in virtual time: memory stays at the budget (a task test: the
// budget plus 64 MB at most).
func TestMemoryStaysAtTheBudgetOverAnHour(t *testing.T) {
	if testing.Short() {
		t.Skip("an hour of synthetic frames")
	}
	for _, c := range []struct {
		name       string
		fps, kbps  int
		minWindow  time.Duration
		maxWindow  time.Duration
		wantWindow bool
	}{
		{"2160p60 35 Mbit/s", 60, 35000, 30 * time.Second, 70 * time.Second, true},
		{"1080p60 12 Mbit/s", 60, 12000, 100 * time.Second, 200 * time.Second, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			const budget = 200 << 20
			r := NewRing(budget)
			s := newSynth(c.fps, c.kbps, 2*time.Second, true)
			var m0, m1 runtime.MemStats
			runtime.GC()
			runtime.ReadMemStats(&m0)
			now := feed(r, s, time.Unix(1_800_000_000, 0), time.Hour)
			runtime.GC()
			runtime.ReadMemStats(&m1)
			w := r.Window(now)
			t.Logf("window %v, held %d MB, heap %d MB, %d groups", w.Span.Round(time.Second), w.Bytes>>20, m1.HeapAlloc>>20, w.Groups)
			assert.LessOrEqual(t, w.Bytes, budget+16<<20)
			assert.LessOrEqual(t, m1.HeapAlloc, uint64(budget)+64<<20, "heap above the budget and 64 MB")
			assert.GreaterOrEqual(t, w.Span, c.minWindow)
			assert.LessOrEqual(t, w.Span, c.maxWindow)
		})
	}
}

func FuzzAppendAndSeek(f *testing.F) {
	f.Add(rtpPacket(96, 1, 1, true, []byte{0x65, 1, 2}), byte(0))
	f.Add(rtpPacket(96, 1, 1, true, []byte{24, 0, 3, 0x67, 1, 2}), byte(1))
	f.Add(rtpPacket(96, 1, 1, false, []byte{28, 0x85, 1}), byte(0))
	f.Add([]byte{0x90, 0x60, 0, 1, 0, 0, 0, 1, 0, 0, 0, 1, 0xBE, 0xDE, 0, 5, 1, 2, 3}, byte(0))
	f.Fuzz(func(t *testing.T, b []byte, k byte) {
		r := NewRing(1 << 20)
		at := time.Unix(1_800_000_000, 0)
		kind := Video
		if k&1 == 1 {
			kind = Audio
		}
		r.Append(Video, rtpPacket(96, 0, 7, true, []byte{0x65, 1}), at)
		for i := 0; i < 3; i++ {
			r.Append(kind, b, at.Add(time.Duration(i)*time.Millisecond))
		}
		_ = IsKeyStart(b)
		if c, _, _ := r.SeekBefore(0, at.Add(time.Second)); c != nil {
			for {
				if _, _, _, ok := c.Next(nil); !ok {
					break
				}
			}
		}
	})
}

func BenchmarkAppend4K60(b *testing.B)    { benchAppend(b, 60, 35000) }
func BenchmarkAppend1080p60(b *testing.B) { benchAppend(b, 60, 12000) }

// benchAppend measures Append alone, on frames made beforehand.
func benchAppend(b *testing.B, fps, kbps int) {
	r := NewRing(200 << 20)
	s := newSynth(fps, kbps, 2*time.Second, true)
	var frames [][]pkt
	t := time.Unix(1_800_000_000, 0)
	for i := 0; i < 240; i++ {
		frames = append(frames, s.frame(t))
		t = t.Add(time.Second / time.Duration(fps))
	}
	b.ReportAllocs()
	b.ResetTimer()
	n := 0
	for round := uint32(0); n < b.N; round++ {
		for _, f := range frames {
			for _, p := range f {
				if n >= b.N {
					break
				}
				q := append([]byte(nil), p.data...) // a fresh copy, as the network hands one
				binary.BigEndian.PutUint32(q[4:], binary.BigEndian.Uint32(q[4:])+round*400000)
				r.Append(Video, q, t)
				n++
				t = t.Add(200 * time.Microsecond)
			}
		}
	}
}

// A cursor whose group was dropped for the budget ends: it never reads a slab that was reused.
func TestCursorOvertakenByEvictionEnds(t *testing.T) {
	r := NewRing(6 << 20)
	s := newSynth(60, 12000, 2*time.Second, true)
	start := time.Unix(1_800_000_000, 0)
	now := feed(r, s, start, 6*time.Second)
	c, _, _ := r.SeekBefore(time.Hour, now)
	require.NotNil(t, c)
	_, _, _, ok := c.Next(nil)
	require.True(t, ok)
	now = feed(r, s, now, 30*time.Second) // the group under the cursor is long gone
	_, _, _, ok = c.Next(nil)
	assert.False(t, ok)
	assert.True(t, c.Dropped(), "the caller can tell an overtaken cursor from one that waits for more")
	c2, _, _ := r.SeekBefore(0, now)
	for {
		if _, _, _, ok := c2.Next(nil); !ok {
			break
		}
	}
	assert.False(t, c2.Dropped(), "a cursor at the end of the ring only waits")
}

// Writers and readers at once: nothing races (checked under -race) and a reader sees whole packets.
func TestConcurrentAppendAndRead(t *testing.T) {
	r := NewRing(4 << 20)
	s := newSynth(60, 12000, 2*time.Second, true)
	start := time.Unix(1_800_000_000, 0)
	done := make(chan struct{})
	go func() {
		defer close(done)
		feed(r, s, start, 20*time.Second)
	}()
	for {
		select {
		case <-done:
			return
		default:
		}
		if c, _, _ := r.SeekBefore(2*time.Second, start.Add(20*time.Second)); c != nil {
			for {
				p, _, _, ok := c.Next(nil)
				if !ok {
					break
				}
				require.GreaterOrEqual(t, len(p), 13)
				require.EqualValues(t, 2, p[0]>>6, "a whole RTP packet")
			}
		}
	}
}

// feedRate feeds d of a stream of fps pictures a second at kbps with a key picture every key, into r.
func feedRate(r *Ring, fps, kbps int, key time.Duration, d time.Duration) time.Time {
	s := newSynth(fps, kbps, key, true)
	s.idrX = 2
	return feed(r, s, time.Unix(1_800_000_000, 0), d)
}

func heapAfterGC() uint64 {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc
}

// The budget counts the memory the ring really holds, not the bytes of payload in it. A source that
// sends a tiny key picture four times a second (the shortest group) must not make the ring hold a
// slab per group beyond what the budget says (the acceptance probe: 50 MB budget, 4 pictures a
// second at 16 kbit/s, ten minutes: the ring said 4 MB and held 600).
func TestTinyGroupsDoNotGrowTheHeapBeyondTheBudget(t *testing.T) {
	const budget = 50 << 20
	base := heapAfterGC()
	r := NewRing(budget)
	now := feedRate(r, 4, 16, DefaultMinGroup, 10*time.Minute)
	held := heapAfterGC() - base
	w := r.Window(now)
	t.Logf("held %d MB for a budget of %d MB: window %v, %d groups, counted %d MB", held>>20, budget>>20, w.Span.Round(time.Second), w.Groups, w.Bytes>>20)
	assert.LessOrEqual(t, held, uint64(budget)+16<<20, "the heap the ring holds is its budget and a margin")
	assert.LessOrEqual(t, w.Bytes, budget+budget/10, "what the ring counts is what it holds")
	runtime.KeepAlive(r)
}

// An ordinary stream with short groups: the heap is close to the budget, not several times it.
func TestOrdinaryStreamWithShortGroupsHoldsWhatTheBudgetSays(t *testing.T) {
	const budget = 50 << 20
	base := heapAfterGC()
	r := NewRing(budget)
	now := feedRate(r, 30, 1000, DefaultMinGroup, 10*time.Minute)
	held := heapAfterGC() - base
	w := r.Window(now)
	t.Logf("held %d MB for a budget of %d MB: window %v, %d groups, counted %d MB", held>>20, budget>>20, w.Span.Round(time.Second), w.Groups, w.Bytes>>20)
	assert.LessOrEqual(t, held, uint64(float64(budget)*1.25), "at most about a fifth over the budget")
	assert.LessOrEqual(t, w.Bytes, budget+budget/10)
	assert.Greater(t, w.Span, 30*time.Second, "the window is not thrown away by the accounting")
	runtime.KeepAlive(r)
}
