package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pion/rtp"
	"github.com/pion/rtp/codecs"

	"github.com/echofog/echofog-core/pkg/videolayer"
)

// Stream-load bot (STREAM-LOAD-1): the media side. A trace holds the sizes and key flags of the frames
// of a real encode (ffmpeg, H.264); the streamer plays it in real time as synthetic access units of
// exactly those sizes, packetizes them the way the desktop's capture does (RTP, FU-A, the layer mark,
// the pacer) and hands the packets to the call manager's PublishLocalRTP.

// slFrame is one frame of a trace.
type slFrame struct {
	Size int  `json:"s"`
	Key  bool `json:"k,omitempty"`
}

// slTrace is the file `streamload-trace` writes.
type slTrace struct {
	Name   string    `json:"name"`
	FPS    int       `json:"fps"`
	Kbps   float64   `json:"kbps"`
	Frames []slFrame `json:"frames"`
}

func (t *slTrace) validate() error {
	if t.FPS <= 0 || len(t.Frames) == 0 {
		return errors.New("trace: no frames or no fps")
	}
	for i, f := range t.Frames {
		if f.Size < 64 {
			return fmt.Errorf("trace: frame %d is %d bytes", i, f.Size)
		}
	}
	if !t.Frames[0].Key {
		return errors.New("trace: the first frame is not a keyframe")
	}
	return nil
}

func loadTrace(path string) (*slTrace, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var t slTrace
	if err := json.Unmarshal(raw, &t); err != nil {
		return nil, fmt.Errorf("trace %s: %w", path, err)
	}
	return &t, t.validate()
}

// cmdStreamloadTrace turns an Annex-B H.264 file (ffmpeg -f h264) into a trace file.
func cmdStreamloadTrace(args []string) error {
	fs := flag.NewFlagSet("streamload-trace", flag.ContinueOnError)
	in := fs.String("in", "", "Annex-B H.264 file")
	out := fs.String("out", "", "trace file to write")
	fps := fs.Int("fps", 0, "frame rate of the clip")
	name := fs.String("name", "", "trace name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *in == "" || *out == "" || *fps <= 0 {
		return errors.New("usage: efv2 streamload-trace --in clip.h264 --out trace.json --fps N [--name NAME]")
	}
	raw, err := os.ReadFile(*in)
	if err != nil {
		return err
	}
	t := &slTrace{Name: *name, FPS: *fps, Frames: accessUnitSizes(raw)}
	if t.Name == "" {
		t.Name = *in
	}
	var total int
	for _, f := range t.Frames {
		total += f.Size
	}
	if len(t.Frames) > 0 {
		t.Kbps = float64(total) * 8 / (float64(len(t.Frames)) / float64(*fps)) / 1000
	}
	if err := t.validate(); err != nil {
		return err
	}
	b, _ := json.Marshal(t)
	if err := os.WriteFile(*out, b, 0o644); err != nil {
		return err
	}
	keys := 0
	for _, f := range t.Frames {
		if f.Key {
			keys++
		}
	}
	fmt.Printf("%s: %d frames, %d keyframes, %.0f kbit/s\n", t.Name, len(t.Frames), keys, t.Kbps)
	return nil
}

// accessUnitSizes splits an Annex-B stream at access unit delimiters (NAL type 9; the clips are made
// with aud=1) and reports each unit's size and whether it holds an IDR slice.
func accessUnitSizes(b []byte) []slFrame {
	var out []slFrame
	start, key := -1, false
	flush := func(end int) {
		if start >= 0 && end > start {
			out = append(out, slFrame{Size: end - start, Key: key})
		}
		key = false
	}
	for i := 0; i+4 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 {
			continue
		}
		hdr := -1
		if b[i+2] == 1 {
			hdr = i + 3
		} else if b[i+2] == 0 && b[i+3] == 1 {
			hdr = i + 4
		}
		if hdr < 0 || hdr >= len(b) {
			continue
		}
		switch b[hdr] & 0x1f {
		case 9:
			flush(i)
			start = i
		case 5:
			key = true
		}
		i = hdr
	}
	flush(len(b))
	return out
}

// slUUID tags the SEI of a stamp.
var slUUID = [16]byte{'e', 'f', 's', 'l', 'o', 'a', 'd', '-', 's', 't', 'a', 'm', 'p', 0, 1, 0}

const slStampLen = 4 + 3 + 16 + 4 + 8 + 1 // start code, NAL header, SEI type, size, uuid, frame, ns, trailing

// slStamp is the number of a frame and the time it was handed to the pacer (ns, the host clock).
type slStamp struct {
	Frame uint32
	NS    int64
}

// buildAU makes the access unit of one frame: a stamp SEI and a slice of the trace's size.
func buildAU(f slFrame, n uint32, ns int64, tid uint8, noise []byte) []byte {
	au := make([]byte, 0, f.Size+slStampLen)
	au = append(au, 0, 0, 0, 1, 0x06, 0x05, 28)
	au = append(au, slUUID[:]...)
	au = binary.BigEndian.AppendUint32(au, n)
	au = binary.BigEndian.AppendUint64(au, uint64(ns))
	au = append(au, 0x80)
	hdr := byte(0x41) // a reference P slice
	switch {
	case f.Key:
		hdr = 0x65
	case tid >= 2:
		hdr = 0x01 // nal_ref_idc 0: nothing refers to it
	}
	body := f.Size - slStampLen - 5
	if body < 16 {
		body = 16
	}
	au = append(au, 0, 0, 0, 1, hdr, 0x88)
	off := int(n*2654435761) % (len(noise) - body%len(noise) + 1)
	for body > 0 {
		c := min(body, len(noise)-off)
		au = append(au, noise[off:off+c]...)
		body -= c
		off = 0
	}
	return au
}

// parseStamp reads the stamp of the first packet of a frame: an H.264 single-NAL SEI.
func parseStamp(payload []byte) (slStamp, bool) {
	if len(payload) < 3+16+4+8 || payload[0]&0x1f != 6 || payload[1] != 5 || payload[2] != 28 {
		return slStamp{}, false
	}
	if !bytes.Equal(payload[3:19], slUUID[:]) {
		return slStamp{}, false
	}
	return slStamp{Frame: binary.BigEndian.Uint32(payload[19:23]), NS: int64(binary.BigEndian.Uint64(payload[23:31]))}, true
}

// l1t3 is the layer a frame is in, by its place in the L1T3 pattern the capture uses: base, top,
// middle, top.
func l1t3(i int, key bool) (tid uint8, discardable bool) {
	switch {
	case key || i%4 == 0:
		return 0, false
	case i%4 == 2:
		return 1, false
	}
	return 2, true
}

// slPacketizer packetizes access units into marked RTP packets of at most mtu bytes.
type slPacketizer struct {
	mtu  int
	ssrc uint32
	seq  uint16
	pl   codecs.H264Payloader
	rec  *uint32 // the frame being packed is a recovery frame that goes on from this timestamp
}

func (p *slPacketizer) packets(au []byte, ts uint32, tid uint8, discardable, key, layered bool) [][]byte {
	room := p.mtu - 12
	if layered {
		room -= videolayer.ExtensionLen
		if p.rec != nil {
			room -= videolayer.RecoveryExtra
		}
	}
	payloads := p.pl.Payload(uint16(room), au)
	out := make([][]byte, 0, len(payloads))
	for i, pl := range payloads {
		pkt := rtp.Packet{Header: rtp.Header{Version: 2, PayloadType: 112, SequenceNumber: p.seq, Timestamp: ts, SSRC: p.ssrc,
			Marker: i == len(payloads)-1}, Payload: pl}
		if layered {
			m := videolayer.Mark{TID: tid, Start: i == 0, End: i == len(payloads)-1, Key: key, Discardable: discardable,
				Index: uint16(i), Count: uint16(len(payloads))}
			pkt.Header.Extension, pkt.Header.ExtensionProfile = true, 0xBEDE
			if err := pkt.Header.SetExtension(videolayer.ExtensionID, m.Data()); err != nil {
				continue
			}
			if p.rec != nil {
				if err := pkt.Header.SetExtension(videolayer.RecoveryID, videolayer.RecoveryData(*p.rec)); err != nil {
					continue
				}
			}
		}
		b, err := pkt.Marshal()
		if err != nil {
			continue
		}
		p.seq++
		out = append(out, b)
	}
	return out
}

// The pacer is the desktop capture's (nativecap/rtp.go): a token bucket at 2.5 times the bitrate on a
// 1 ms tick, faster when the oldest frame would wait over 100 ms.
const (
	slPacingFactor = 2.5
	slMaxDelay     = 100 * time.Millisecond
	slTick         = time.Millisecond
	slBurst        = 2 * time.Millisecond
)

type slPaced struct {
	packets  [][]byte
	enqueued time.Time
}

type slPacer struct {
	publish func([]byte)
	bitrate atomic.Uint64 // bit/s
	mu      sync.Mutex
	queue   []*slPaced
	queued  int
	wake    chan struct{}
	stop    chan struct{}
	done    chan struct{}

	Packets, Bytes, Frames atomic.Uint64
	MaxDelayNS             atomic.Int64
}

func newSLPacer(publish func([]byte), bitrate uint64) *slPacer {
	p := &slPacer{publish: publish, wake: make(chan struct{}, 1), stop: make(chan struct{}), done: make(chan struct{})}
	p.bitrate.Store(bitrate)
	go p.run()
	return p
}

func (p *slPacer) push(packets [][]byte) {
	if len(packets) == 0 {
		return
	}
	n := 0
	for _, b := range packets {
		n += len(b)
	}
	p.mu.Lock()
	p.queue = append(p.queue, &slPaced{packets: packets, enqueued: time.Now()})
	p.queued += n
	p.mu.Unlock()
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Backlog is the bytes waiting in the pacer.
func (p *slPacer) Backlog() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.queued
}

func (p *slPacer) rate(queued int, age time.Duration) float64 {
	r := slPacingFactor * float64(p.bitrate.Load()) / 8
	left := max(slMaxDelay-age, slTick)
	return max(r, float64(queued)/left.Seconds())
}

func (p *slPacer) run() {
	defer close(p.done)
	var budget float64
	last := time.Now()
	for {
		p.mu.Lock()
		empty := len(p.queue) == 0
		p.mu.Unlock()
		if empty {
			select {
			case <-p.stop:
				return
			case <-p.wake:
			}
			budget, last = math.MaxFloat64, time.Now()
		}
		now := time.Now()
		p.mu.Lock()
		if len(p.queue) == 0 {
			p.mu.Unlock()
			continue
		}
		r := p.rate(p.queued, now.Sub(p.queue[0].enqueued))
		budget = min(budget+r*now.Sub(last).Seconds(), max(r*slBurst.Seconds(), 1500))
		last = now
		var out [][]byte
		for budget > 0 && len(p.queue) > 0 {
			f := p.queue[0]
			b := f.packets[0]
			f.packets = f.packets[1:]
			out = append(out, b)
			budget -= float64(len(b))
			p.queued -= len(b)
			if len(f.packets) == 0 {
				if d := now.Sub(f.enqueued).Nanoseconds(); d > p.MaxDelayNS.Load() {
					p.MaxDelayNS.Store(d)
				}
				p.queue = p.queue[1:]
				p.Frames.Add(1)
			}
		}
		p.mu.Unlock()
		for _, b := range out {
			p.publish(b)
			p.Packets.Add(1)
			p.Bytes.Add(uint64(len(b)))
		}
		select {
		case <-p.stop:
			return
		case <-time.After(slTick):
		}
	}
}

func (p *slPacer) close() {
	select {
	case <-p.stop:
	default:
		close(p.stop)
	}
	<-p.done
}

// slNoise is a buffer of incompressible bytes the slices are cut from.
func slNoise() []byte {
	b := make([]byte, 1<<20)
	r := rand.New(rand.NewSource(7))
	_, _ = r.Read(b)
	for i := 0; i+2 < len(b); i++ { // no start codes inside a slice
		if b[i] == 0 && b[i+1] == 0 && b[i+2] <= 1 {
			b[i+2] = 0x55
		}
	}
	return b
}
