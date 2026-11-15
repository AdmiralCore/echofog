package behaviour

import (
	"bytes"
	"encoding/binary"
	"math"
	"net"
	"sync"
	"testing"
	"time"

	mp4codecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/echofog/echofog-core/internal/services/call/rewind"
)

// The clip of a stream is lined up by when picture and sound ARRIVED, which is what the viewer saw
// live. When the two travel with different delays (the sound has the priority lane, the picture
// queues behind its own big frames), the clip carries the same offset the viewer saw. This test sends
// a stream whose source times are known through two netem paths with different delays, cuts a clip
// from what a receiver got, and measures how far the clip's sound is from the picture it belongs to.

var (
	avSPS = []byte{0x67, 0x64, 0x00, 0x28, 0xac, 0xd9, 0x40, 0x78, 0x02, 0x27, 0xe5, 0xc0, 0x44, 0x00, 0x00, 0x03, 0x00, 0x04, 0x00, 0x00, 0x03, 0x00, 0xf0, 0x3c, 0x60, 0xc6, 0x58}
	avPPS = []byte{0x68, 0xeb, 0xe3, 0xcb, 0x22, 0xc0}
)

func avRTP(pt byte, seq uint16, ts uint32, marker bool, payload []byte) []byte {
	b := make([]byte, 12+len(payload))
	b[0] = 0x80
	b[1] = pt
	if marker {
		b[1] |= 0x80
	}
	binary.BigEndian.PutUint16(b[2:], seq)
	binary.BigEndian.PutUint32(b[4:], ts)
	binary.BigEndian.PutUint32(b[8:], 0x0A0B0C0D)
	copy(b[12:], payload)
	return b
}

// avReceiver collects the datagrams of two lanes into a ring, by arrival, in sequence order per lane
// (the call's dispatcher hands units over in order; netem's timers can swap two sent together).
type avReceiver struct {
	conn net.PacketConn
	ring *rewind.Ring
	wg   sync.WaitGroup
}

type avLane struct {
	started bool
	next    uint16
	held    map[uint16][]byte
}

func (l *avLane) take(ring *rewind.Ring, kind rewind.Kind, pkt []byte, at time.Time) {
	seq := binary.BigEndian.Uint16(pkt[2:])
	if !l.started {
		l.started, l.next = true, seq
	}
	if l.held == nil {
		l.held = map[uint16][]byte{}
	}
	l.held[seq] = pkt
	for {
		p, ok := l.held[l.next]
		if !ok {
			return
		}
		delete(l.held, l.next)
		ring.Append(kind, p, at)
		l.next++
	}
}

func newAVReceiver(t *testing.T) *avReceiver {
	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	require.NoError(t, err)
	r := &avReceiver{conn: conn, ring: rewind.NewRing(64 << 20)}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		buf := make([]byte, 2048)
		var video, audio avLane
		for {
			n, _, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < 14 {
				continue
			}
			pkt := append([]byte(nil), buf[1:n]...)
			if buf[0] == 'a' {
				audio.take(r.ring, rewind.Audio, pkt, time.Now())
			} else {
				video.take(r.ring, rewind.Video, pkt, time.Now())
			}
		}
	}()
	t.Cleanup(func() { _ = conn.Close(); r.wg.Wait() })
	return r
}

// stream sends d of a 30 fps picture (a key picture every 2 s) and 20 ms sound through the two
// paths; every packet carries its index so the clip can be read back against the source times.
func (r *avReceiver) stream(t *testing.T, videoPath, audioPath string, d time.Duration) {
	vc, err := net.Dial("udp", videoPath)
	require.NoError(t, err)
	defer vc.Close()
	ac, err := net.Dial("udp", audioPath)
	require.NoError(t, err)
	defer ac.Close()
	start := time.Now()
	var vseq, aseq uint16
	frame, apkt := 0, 0
	for time.Since(start) < d {
		// everything due by now, in source order
		due := time.Since(start)
		for time.Duration(apkt)*20*time.Millisecond <= due {
			p := make([]byte, 60)
			binary.BigEndian.PutUint32(p, uint32(apkt))
			_, _ = ac.Write(append([]byte{'a'}, avRTP(111, aseq, uint32(apkt)*960, false, p)...))
			aseq++
			apkt++
		}
		for time.Duration(frame)*time.Second/30 <= due {
			key := frame%60 == 0
			ts := uint32(frame) * 3000
			var nals [][]byte
			if key {
				nals = append(nals, avSPS, avPPS)
			}
			body := make([]byte, 600)
			binary.BigEndian.PutUint32(body[1:], uint32(frame))
			if key {
				body[0] = 0x65
			} else {
				body[0] = 0x41
			}
			nals = append(nals, body)
			for i, n := range nals {
				_, _ = vc.Write(append([]byte{'v'}, avRTP(96, vseq, ts, i == len(nals)-1, n)...))
				vseq++
			}
			frame++
		}
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(400 * time.Millisecond) // what is still in the paths
}

// syncError cuts the clip, reads each sample's index and presentation time back, and returns the
// worst distance between where the sound is and where it belongs against the picture, in ms.
func syncError(t *testing.T, ring *rewind.Ring, last time.Duration) (worst, mean float64) {
	cur, _, ok := ring.SeekAfter(last, time.Now())
	require.True(t, ok)
	var buf bytes.Buffer
	info, err := rewind.WriteClip(cur, &buf, rewind.ClipLimits{MaxBytes: 64 << 20})
	require.NoError(t, err)
	require.Zero(t, info.DroppedFrames, "nothing was lost on these paths")
	var p pmp4.Presentation
	require.NoError(t, p.Unmarshal(bytes.NewReader(buf.Bytes())))
	var vt, at *pmp4.Track
	for _, tr := range p.Tracks {
		switch tr.Codec.(type) {
		case *mp4codecs.H264:
			vt = tr
		case *mp4codecs.Opus:
			at = tr
		}
	}
	require.NotNil(t, vt)
	require.NotNil(t, at)

	// presentation time (seconds) of every picture and sound, against its source time
	vpts := map[uint32]float64{}
	var cum float64
	for _, s := range vt.Samples {
		pl, err := s.GetPayload()
		require.NoError(t, err)
		vpts[binary.BigEndian.Uint32(pl[5:])] = cum
		cum += float64(s.Duration) / float64(vt.TimeScale)
	}
	apts := map[uint32]float64{}
	cum = float64(at.TimeOffset) / float64(at.TimeScale)
	for _, s := range at.Samples {
		pl, err := s.GetPayload()
		require.NoError(t, err)
		apts[binary.BigEndian.Uint32(pl)] = cum
		cum += float64(s.Duration) / float64(at.TimeScale)
	}
	// pair pictures and sounds of (nearly) the same source time
	var errs []float64
	for f, vp := range vpts {
		srcV := float64(f) / 30
		a := uint32(math.Round(srcV / 0.02))
		ap, ok := apts[a]
		if !ok {
			continue
		}
		srcA := float64(a) * 0.02
		errs = append(errs, math.Abs((ap-vp)-(srcA-srcV))*1000)
	}
	require.Greater(t, len(errs), 50, "enough pairs to measure")
	var sum float64
	for _, e := range errs {
		worst = math.Max(worst, e)
		sum += e
	}
	return worst, sum / float64(len(errs))
}

func TestClipAudioVideoSkewAgainstSourceWithDifferentLaneDelays(t *testing.T) {
	if testing.Short() {
		t.Skip("real time paths")
	}
	for _, c := range []struct {
		name       string
		video, aud time.Duration
		bound      float64 // ms: the most the clip may be off the source alignment
	}{
		{"same delay on both lanes", 60 * time.Millisecond, 60 * time.Millisecond, 40},
		{"picture 80 ms later than sound", 120 * time.Millisecond, 40 * time.Millisecond, 100},
	} {
		t.Run(c.name, func(t *testing.T) {
			recv := newAVReceiver(t)
			vn, err := StartNetem(recv.conn.LocalAddr().String(), NetemConfig{Delay: c.video, Seed: 1})
			require.NoError(t, err)
			defer vn.Close()
			an, err := StartNetem(recv.conn.LocalAddr().String(), NetemConfig{Delay: c.aud, Seed: 2})
			require.NoError(t, err)
			defer an.Close()
			recv.stream(t, vn.Addr(), an.Addr(), 9*time.Second)
			worst, mean := syncError(t, recv.ring, 7*time.Second)
			t.Logf("lane delays video %v audio %v: the clip's sound is off by %.0f ms at most, %.0f ms on average", c.video, c.aud, worst, mean)
			assert.LessOrEqual(t, worst, c.bound, "the clip keeps picture and sound within the bound of the source alignment")
		})
	}
}
