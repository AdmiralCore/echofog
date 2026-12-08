//go:build !android && !ios

package rewind

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	mp4codecs "github.com/bluenviron/mediacommon/v2/pkg/formats/mp4/codecs"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/pmp4"
)

// Errors of a clip.
var (
	// ErrNoClip means there is nothing to cut: no cursor, or no picture a decoder could start from.
	ErrNoClip = errors.New("rewind: nothing to cut a clip from")
	// ErrClipTooLarge means the clip would be bigger than the limit; shorten it.
	ErrClipTooLarge = errors.New("rewind: the clip is too large")
)

const (
	videoClock = 90000
	audioClock = 48000
)

// ClipLimits bound a clip.
type ClipLimits struct {
	MaxBytes    int           // of picture and sound together
	MaxDuration time.Duration // 0: no limit but what the cursor holds; counted from From when that is set
	// From is when the clip is to start playing. The cursor starts at the key picture before it; the clip holds the
	// pictures from that key picture on (the decoder needs them) and its edit list starts the playing at From,
	// so the clip is as long as asked (PIC-KF-2). Zero: the clip plays from the cursor's first picture.
	From time.Time
}

// ClipInfo describes a clip that was written.
type ClipInfo struct {
	Duration      time.Duration
	VideoFrames   int
	AudioPackets  int
	DroppedFrames int // pictures left out after a hole in the stream
	Bytes         int // of picture and sound, before the container
}

type videoSample struct {
	ts   uint32
	avcc []byte
	sync bool
	at   time.Time
}

// depacketizer turns the video RTP packets of a clip into access units.
type depacketizer struct {
	haveSeq  bool
	lastSeq  uint16
	curTS    uint32
	haveAU   bool
	curAt    time.Time
	nalus    [][]byte
	broken   bool
	fu       []byte
	fuOn     bool
	needKey  bool
	dropped  int
	sps, pps []byte
	changed  bool // the parameter sets changed under the clip: it ends there
	out      []videoSample
	bytes    int
}

func (d *depacketizer) packet(seq uint16, ts uint32, payload []byte, at time.Time) {
	// The same number twice is not a hole: the ring writes the parameter sets it caches at the start
	// of a group with the number of the picture that follows them.
	if d.haveSeq && seq != d.lastSeq+1 && seq != d.lastSeq {
		// a hole: the picture it fell in is broken, and so is what follows until a key picture
		d.broken, d.fuOn, d.needKey = true, false, true
	}
	d.haveSeq, d.lastSeq = true, seq
	d.add(ts, payload, at)
}

func (d *depacketizer) add(ts uint32, payload []byte, at time.Time) {
	if len(payload) == 0 {
		return
	}
	if d.haveAU && ts != d.curTS {
		d.flush()
	}
	if !d.haveAU {
		d.haveAU, d.curTS, d.curAt = true, ts, at
	}
	switch t := payload[0] & 0x1F; {
	case t >= 1 && t <= 23:
		d.nalus = append(d.nalus, append([]byte(nil), payload...)) // the caller reuses its buffer
	case t == 24: // STAP-A
		for i := 1; i+2 <= len(payload); {
			n := int(binary.BigEndian.Uint16(payload[i:]))
			if n == 0 || i+2+n > len(payload) {
				d.broken = true
				break
			}
			d.nalus = append(d.nalus, append([]byte(nil), payload[i+2:i+2+n]...))
			i += 2 + n
		}
	case t == 28 && len(payload) >= 2: // FU-A
		start, end := payload[1]&0x80 != 0, payload[1]&0x40 != 0
		if start {
			d.fu = append(d.fu[:0], payload[0]&0xE0|payload[1]&0x1F)
			d.fuOn = true
		}
		if !d.fuOn {
			d.broken = true
			return
		}
		d.fu = append(d.fu, payload[2:]...)
		if len(d.fu) > 1<<22 {
			d.broken, d.fuOn = true, false
			return
		}
		if end {
			d.nalus = append(d.nalus, append([]byte(nil), d.fu...))
			d.fuOn = false
		}
	default:
		d.broken = true // an aggregation or a type this clip does not carry
	}
}

// flush closes the access unit being collected.
func (d *depacketizer) flush() {
	nalus, broken := d.nalus, d.broken || d.fuOn
	d.nalus, d.broken, d.fuOn, d.haveAU = nil, false, false, false
	if broken {
		d.needKey = true
	}
	if len(nalus) == 0 {
		return
	}
	var keep [][]byte
	idr := false
	for _, n := range nalus {
		if len(n) == 0 {
			continue
		}
		switch n[0] & 0x1F {
		case 7:
			if d.sps != nil && !bytes.Equal(d.sps, n) {
				d.changed = true
			} else if d.sps == nil {
				d.sps = append([]byte(nil), n...)
			}
		case 8:
			if d.pps != nil && !bytes.Equal(d.pps, n) {
				d.changed = true
			} else if d.pps == nil {
				d.pps = append([]byte(nil), n...)
			}
		case 9, 12: // access unit delimiter, filler
		case 5:
			idr = true
			keep = append(keep, n)
		default:
			keep = append(keep, n)
		}
	}
	if broken || len(keep) == 0 || d.changed {
		d.dropped++
		return
	}
	if d.needKey && !idr {
		d.dropped++
		return
	}
	if idr {
		d.needKey = false
	}
	b, err := h264.AVCC(keep).Marshal()
	if err != nil {
		d.dropped++
		d.needKey = true
		return
	}
	d.bytes += len(b)
	d.out = append(d.out, videoSample{ts: d.curTS, avcc: b, sync: idr, at: d.curAt})
}

type audioSample struct {
	ts      uint32
	payload []byte
	at      time.Time
}

// base is what a clip's length is counted from: the asked start, else the first picture.
func base(t0 time.Time, lim ClipLimits) time.Time {
	if !lim.From.IsZero() {
		return lim.From
	}
	return t0
}

// WriteClip reads c to its end and writes an MP4 (H.264 and Opus) to w. Nothing is written when the
// clip is refused (too large, nothing to cut). The sound is lined up with the picture by when each arrived.
func WriteClip(c *Cursor, w io.Writer, lim ClipLimits) (ClipInfo, error) {
	if c == nil {
		return ClipInfo{}, ErrNoClip
	}
	var d depacketizer
	d.needKey = true
	var audio []audioSample
	audioBytes := 0
	var buf []byte
	var t0 time.Time
	for {
		p, kind, at, ok := c.Next(buf)
		if !ok {
			break
		}
		buf = p
		ts, payload, good := payloadOf(p)
		if !good {
			continue
		}
		if kind == Video {
			if t0.IsZero() {
				t0 = at
			}
			if lim.MaxDuration > 0 && at.Sub(base(t0, lim)) > lim.MaxDuration {
				break
			}
			d.packet(binary.BigEndian.Uint16(p[2:]), ts, payload, at)
			if d.changed {
				break
			}
		} else if !t0.IsZero() && (lim.MaxDuration <= 0 || at.Sub(base(t0, lim)) <= lim.MaxDuration) {
			audio = append(audio, audioSample{ts: ts, payload: append([]byte(nil), payload...), at: at})
			audioBytes += len(payload)
		}
		if lim.MaxBytes > 0 && d.bytes+audioBytes > lim.MaxBytes {
			return ClipInfo{}, ErrClipTooLarge
		}
	}
	if d.haveAU && !d.changed {
		d.flush()
	}
	if len(d.out) == 0 || d.sps == nil || d.pps == nil {
		return ClipInfo{}, ErrNoClip
	}
	if lim.MaxBytes > 0 && d.bytes+audioBytes > lim.MaxBytes {
		return ClipInfo{}, ErrClipTooLarge
	}
	// the picture starts the clip; the sound before it is left out
	first := d.out[0].at
	for len(audio) > 0 && audio[0].at.Before(first) {
		audio = audio[1:]
	}

	pres := pmp4.Presentation{}
	vt := &pmp4.Track{ID: 1, TimeScale: videoClock, Codec: &mp4codecs.H264{SPS: d.sps, PPS: d.pps}}
	var vdur uint64
	// the first picture that plays: the first that arrived at From or later (the ones before it only feed the decoder)
	var skip uint32
	if !lim.From.IsZero() {
		for _, s := range d.out {
			if !s.at.Before(lim.From) {
				skip = s.ts - d.out[0].ts
				break
			}
		}
	}
	for i, s := range d.out {
		dur := uint32(videoClock / 30)
		if i+1 < len(d.out) {
			dur = d.out[i+1].ts - s.ts
		} else if i > 0 {
			dur = vt.Samples[i-1].Duration
		}
		avcc := s.avcc
		vt.Samples = append(vt.Samples, &pmp4.Sample{Duration: dur, IsNonSyncSample: !s.sync, PayloadSize: uint32(len(avcc)),
			GetPayload: func() ([]byte, error) { return avcc, nil }})
		vdur += uint64(dur)
	}
	if skip > 0 {
		vt.TimeOffset = -int32(min(skip, 1<<30))
	}
	pres.Tracks = append(pres.Tracks, vt)
	info := ClipInfo{Duration: time.Duration(vdur-uint64(skip)) * time.Second / videoClock, VideoFrames: len(d.out), DroppedFrames: d.dropped, Bytes: d.bytes + audioBytes}

	if len(audio) > 0 {
		at := &pmp4.Track{ID: 2, TimeScale: audioClock, Codec: &mp4codecs.Opus{ChannelCount: 2}}
		off := int64(audio[0].at.Sub(first)) * audioClock / int64(time.Second) // where the sound starts, from the first picture
		off -= int64(skip) * audioClock / videoClock                           // the playing starts at the first picture that plays
		at.TimeOffset = int32(max(min(off, 1<<30), -(1 << 30)))
		for i, s := range audio {
			dur := uint32(audioClock / 50)
			if i+1 < len(audio) {
				if diff := audio[i+1].ts - s.ts; diff > 0 && diff <= audioClock*10 {
					dur = diff
				}
			} else if i > 0 {
				dur = at.Samples[i-1].Duration
			}
			pl := s.payload
			at.Samples = append(at.Samples, &pmp4.Sample{Duration: dur, PayloadSize: uint32(len(pl)),
				GetPayload: func() ([]byte, error) { return pl, nil }})
		}
		pres.Tracks = append(pres.Tracks, at)
		info.AudioPackets = len(audio)
	}

	// written straight to w: a copy of the whole file in memory would be a third of the clip again.
	// Everything that can refuse a clip was checked above; a write that fails leaves a partial file
	// for the caller to remove.
	if err := pres.Marshal(w); err != nil {
		return ClipInfo{}, err
	}
	return info, nil
}
