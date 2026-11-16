//go:build !android && !ios

package rewind

import (
	"bytes"
	"math/rand"
	"testing"
	"time"

	mp4codecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
	rtpcodecs "github.com/pion/rtp/codecs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// h264Stream is a stream of real access units: Annex B with SPS, PPS and an IDR slice, then P slices,
// cut into RTP packets by pion's own payloader (single NAL, STAP-A and FU-A all appear), plus Opus.
type h264Stream struct {
	fps  int
	gop  int // frames
	rng  *rand.Rand
	pay  rtpcodecs.H264Payloader
	seq  uint16
	n    int
	aseq uint16
}

func newH264Stream(fps, gopFrames int) *h264Stream {
	return &h264Stream{fps: fps, gop: gopFrames, rng: rand.New(rand.NewSource(3))}
}

func (s *h264Stream) frame(at time.Time, sizeP int) []pkt {
	key := s.n%s.gop == 0
	var au []byte
	nal := func(hdr byte, body int) []byte {
		b := make([]byte, 1+body)
		b[0] = hdr
		for i := 1; i < len(b); i++ {
			b[i] = byte(s.rng.Intn(250) + 1) // no start-code look-alikes
		}
		return append([]byte{0, 0, 0, 1}, b...)
	}
	if key {
		au = append(au, 0, 0, 0, 1)
		au = append(au, testSPS...)
		au = append(au, 0, 0, 0, 1)
		au = append(au, testPPS...)
		au = append(au, nal(0x65, sizeP*6)...)
	} else {
		au = append(au, nal(0x41, sizeP)...)
	}
	ts := uint32(s.n) * uint32(90000/s.fps)
	pls := s.pay.Payload(1200, au)
	var out []pkt
	for i, p := range pls {
		out = append(out, pkt{Video, rtpPacket(96, s.seq, ts, i == len(pls)-1, p), at})
		s.seq++
	}
	s.n++
	return out
}

// feedH264 feeds d of the stream into r: 60 fps video, Opus every 20 ms; audioLag delays the sound.
func feedH264(r *Ring, s *h264Stream, start time.Time, d, audioLag time.Duration) time.Time {
	step := time.Second / time.Duration(s.fps)
	nextA := start.Add(audioLag)
	t := start
	for t.Sub(start) < d {
		for ; !nextA.After(t.Add(audioLag)); nextA = nextA.Add(20 * time.Millisecond) {
			r.Append(Audio, rtpPacket(111, s.aseq, uint32(s.aseq)*960, false, make([]byte, 60)), nextA)
			s.aseq++
		}
		for _, p := range s.frame(t, 900) {
			r.Append(Video, p.data, p.at)
		}
		t = t.Add(step)
	}
	return t
}

func parseClip(t *testing.T, b []byte) (video, audio *pmp4.Track) {
	t.Helper()
	var p pmp4.Presentation
	require.NoError(t, p.Unmarshal(bytes.NewReader(b)), "the clip is an MP4 that parses")
	for _, tr := range p.Tracks {
		switch tr.Codec.(type) {
		case *mp4codecs.H264:
			video = tr
		case *mp4codecs.Opus:
			audio = tr
		}
	}
	return video, audio
}

func trackDuration(tr *pmp4.Track) time.Duration {
	var d uint64
	for _, s := range tr.Samples {
		d += uint64(s.Duration)
	}
	return time.Duration(d) * time.Second / time.Duration(tr.TimeScale)
}

// A clip is an MP4 with an H.264 track and an Opus track, the length that was asked within half a
// second, a sync sample first, and the parameter sets in the codec box.
func TestClipIsAnMP4WithBothTracks(t *testing.T) {
	r := NewRing(64 << 20)
	s := newH264Stream(60, 120) // a key picture every 2 s
	start := time.Unix(1_800_000_000, 0)
	now := feedH264(r, s, start, 40*time.Second, 0)

	c, _, ok := r.SeekAfter(30*time.Second, now)
	require.True(t, ok)
	var buf bytes.Buffer
	info, err := WriteClip(c, &buf, ClipLimits{MaxBytes: 64 << 20})
	require.NoError(t, err)

	video, audio := parseClip(t, buf.Bytes())
	require.NotNil(t, video, "an H.264 track")
	require.NotNil(t, audio, "an Opus track")
	h := video.Codec.(*mp4codecs.H264)
	assert.Equal(t, testSPS, h.SPS)
	assert.Equal(t, testPPS, h.PPS)
	assert.False(t, video.Samples[0].IsNonSyncSample, "starts at a key picture")
	assert.InDelta(t, 30, trackDuration(video).Seconds(), 2.1, "30 s asked: at most that, within one group")
	assert.LessOrEqual(t, trackDuration(video), 30*time.Second+500*time.Millisecond)
	assert.InDelta(t, trackDuration(video).Seconds(), trackDuration(audio).Seconds(), 0.5)
	assert.Equal(t, info.VideoFrames, len(video.Samples))
	assert.Zero(t, info.DroppedFrames, "parameter sets with their own numbers, and the ones the ring wrote, are not holes")
	assert.Equal(t, info.AudioPackets, len(audio.Samples))
	assert.InDelta(t, info.Duration.Seconds(), trackDuration(video).Seconds(), 0.1)
	assert.Equal(t, 2, audio.Codec.(*mp4codecs.Opus).ChannelCount)
}

// The sound is lined up with the picture by when each arrived: a sound that came 250 ms late starts
// 250 ms late in the clip, within the 100 ms the product allows.
func TestClipKeepsAudioAndVideoAligned(t *testing.T) {
	r := NewRing(64 << 20)
	s := newH264Stream(60, 120)
	start := time.Unix(1_800_000_000, 0)
	now := feedH264(r, s, start, 20*time.Second, 250*time.Millisecond)
	c, _, ok := r.SeekAfter(10*time.Second, now)
	require.True(t, ok)
	var buf bytes.Buffer
	_, err := WriteClip(c, &buf, ClipLimits{MaxBytes: 64 << 20})
	require.NoError(t, err)
	video, audio := parseClip(t, buf.Bytes())
	require.NotNil(t, audio)
	off := time.Duration(audio.TimeOffset) * time.Second / time.Duration(audio.TimeScale)
	assert.InDelta(t, 250, off.Milliseconds(), 100, "the sound starts when it arrived relative to the picture")
	assert.Zero(t, video.TimeOffset)
}

func TestClipTooLargeIsRefused(t *testing.T) {
	r := NewRing(64 << 20)
	s := newH264Stream(60, 120)
	now := feedH264(r, s, time.Unix(1_800_000_000, 0), 20*time.Second, 0)
	c, _, _ := r.SeekAfter(15*time.Second, now)
	require.NotNil(t, c)
	var buf bytes.Buffer
	_, err := WriteClip(c, &buf, ClipLimits{MaxBytes: 100 << 10})
	assert.ErrorIs(t, err, ErrClipTooLarge)
	assert.Zero(t, buf.Len(), "nothing is written for a clip that is refused")
}

// A hole in the stream (a packet the viewer never got) does not put a broken picture in the clip:
// the pictures up to the next key picture are dropped and the clip still plays.
func TestClipSkipsToTheNextKeyPictureAfterAHole(t *testing.T) {
	r := NewRing(64 << 20)
	s := newH264Stream(60, 120)
	start := time.Unix(1_800_000_000, 0)
	step := time.Second / 60
	t0 := start
	for i := 0; i < 60*10; i++ {
		for k, p := range s.frame(t0, 3000) { // big frames: several packets each
			if i == 150 && k == 1 {
				continue // a packet of one frame is lost
			}
			r.Append(Video, p.data, p.at)
		}
		t0 = t0.Add(step)
	}
	c, _, ok := r.SeekAfter(9*time.Second, t0)
	require.True(t, ok)
	var buf bytes.Buffer
	info, err := WriteClip(c, &buf, ClipLimits{MaxBytes: 64 << 20})
	require.NoError(t, err)
	video, _ := parseClip(t, buf.Bytes())
	require.NotNil(t, video)
	assert.Positive(t, info.DroppedFrames)
	for i, sm := range video.Samples {
		_ = i
		_ = sm
	}
	assert.False(t, video.Samples[0].IsNonSyncSample)
	assert.InDelta(t, 8, trackDuration(video).Seconds(), 2.2, "the timeline keeps its length: the dropped pictures hold the last one")
}

func TestClipWithNoKeyPictureIsRefused(t *testing.T) {
	r := NewRing(1 << 20)
	var buf bytes.Buffer
	c, _, _ := r.SeekAfter(time.Second, time.Now())
	_, err := WriteClip(c, &buf, ClipLimits{MaxBytes: 1 << 20})
	assert.ErrorIs(t, err, ErrNoClip)
}

func FuzzWriteClip(f *testing.F) {
	f.Add([]byte{0x65, 1, 2, 3}, []byte{28, 0x85, 1, 2}, []byte{0x41, 9})
	f.Add([]byte{24, 0, 2, 0x67, 1, 0, 2, 0x68, 2}, []byte{28, 0x05, 3}, []byte{28, 0x45, 3})
	f.Fuzz(func(t *testing.T, a, b, c []byte) {
		r := NewRing(4 << 20)
		at := time.Unix(1_800_000_000, 0)
		r.Append(Video, rtpPacket(96, 1, 1000, false, testSPS), at)
		r.Append(Video, rtpPacket(96, 2, 1000, false, testPPS), at)
		for i, p := range [][]byte{a, b, c} {
			r.Append(Video, rtpPacket(96, uint16(3+i), 1000+uint32(i)*1500, true, p), at.Add(time.Duration(i)*20*time.Millisecond))
			r.Append(Audio, rtpPacket(111, uint16(i), uint32(i)*960, false, p), at.Add(time.Duration(i)*20*time.Millisecond))
		}
		cur, _, ok := r.SeekAfter(time.Hour, at.Add(time.Second))
		if !ok {
			return
		}
		var buf bytes.Buffer
		_, _ = WriteClip(cur, &buf, ClipLimits{MaxBytes: 1 << 20}) // any error is fine, a panic is not
	})
}

// The cursor hands out one reused buffer; a clip made of it must hold the stream's own bytes, not
// whatever the buffer held last.
func TestClipHoldsTheBytesOfTheStream(t *testing.T) {
	r := NewRing(64 << 20)
	s := newH264Stream(60, 60)
	now := feedH264(r, s, time.Unix(1_800_000_000, 0), 6*time.Second, 0)
	c, _, ok := r.SeekAfter(5*time.Second, now)
	require.True(t, ok)
	var buf bytes.Buffer
	_, err := WriteClip(c, &buf, ClipLimits{MaxBytes: 64 << 20})
	require.NoError(t, err)
	var p pmp4.Presentation
	require.NoError(t, p.Unmarshal(bytes.NewReader(buf.Bytes())))
	for _, tr := range p.Tracks {
		if _, isVideo := tr.Codec.(*mp4codecs.H264); !isVideo {
			continue
		}
		first, err := tr.Samples[0].GetPayload()
		require.NoError(t, err)
		require.Greater(t, len(first), 5)
		assert.EqualValues(t, 5, first[4]&0x1F, "the first sample is an IDR slice")
		second, err := tr.Samples[1].GetPayload()
		require.NoError(t, err)
		assert.EqualValues(t, 1, second[4]&0x1F, "the second is a P slice")
	}
}
