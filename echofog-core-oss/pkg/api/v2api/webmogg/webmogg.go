// Package webmogg rewraps what the desktop window records into what a voice message holds (E29-VOICE-1). The web view
// records Opus in a WebM (Matroska) file; a voice message is a mono Opus stream in Ogg. The Opus packets are copied as
// they are, nothing is decoded. Only what such a recorder writes is read: one Opus track, blocks without lacing.
package webmogg

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
)

var (
	ErrWebM     = errors.New("webmogg: not a WebM recording with one mono Opus track")
	ErrTooLarge = errors.New("webmogg: the recording is too large")
)

// MaxInput bounds a recording: five minutes at the recorder's rate stay far below it.
const MaxInput = 4 << 20

// the elements that are read; their IDs keep the length marker
const (
	idHeader     = 0x1a45dfa3
	idSegment    = 0x18538067
	idTracks     = 0x1654ae6b
	idTrackEntry = 0xae
	idTrackNum   = 0xd7
	idCodecID    = 0x86
	idCodecPriv  = 0x63a2
	idCluster    = 0x1f43b675
	idBlockGroup = 0xa0
	idBlock      = 0xa1
	idSimple     = 0xa3
)

const (
	headLen     = 19
	pagePackets = 16       // about a second of 60 ms packets
	maxPacket   = 61298    // the largest Opus packet of one stream (RFC 6716 3.4)
	maxSamples  = 48 * 120 // an Opus packet holds at most 120 ms
)

func bad(what string) error { return fmt.Errorf("%w: %s", ErrWebM, what) }

// vint reads a variable-length number of EBML. With keep the length marker stays (element IDs); unknown reports the
// size whose bits are all ones.
func vint(b []byte, keep bool) (v uint64, n int, unknown bool) {
	if len(b) == 0 || b[0] == 0 {
		return 0, 0, false
	}
	n = 1
	for b[0]&(0x80>>(n-1)) == 0 {
		n++
	}
	if n > len(b) {
		return 0, 0, false
	}
	v = uint64(b[0])
	if !keep {
		v &= 0xff >> n
	}
	unknown = !keep && v == 0xff>>n
	for _, x := range b[1:n] {
		v = v<<8 | uint64(x)
		unknown = unknown && x == 0xff
	}
	return v, n, unknown
}

type track struct {
	number uint64
	codec  string
	head   []byte
}

// parse returns the OpusHead of the one track and its packets.
func parse(b []byte) ([]byte, [][]byte, error) {
	var tracks []track
	var packets [][]byte
	for first := true; len(b) > 0; first = false {
		id, n, _ := vint(b, true)
		if n == 0 || n > 4 {
			return nil, nil, bad("element id")
		}
		size, m, unknown := vint(b[n:], false)
		if m == 0 {
			return nil, nil, bad("element size")
		}
		if first && id != idHeader {
			return nil, nil, bad("no EBML header")
		}
		b = b[n+m:]
		// the parents of what is read are entered, whatever size they claim: the recorder leaves it unknown
		switch id {
		case idSegment, idCluster:
			continue
		}
		if unknown || size > uint64(len(b)) {
			return nil, nil, bad("truncated element")
		}
		switch id {
		case idTracks, idBlockGroup:
			continue
		case idTrackEntry:
			if len(tracks) != 0 {
				return nil, nil, bad("a second track")
			}
			tracks = append(tracks, track{})
			continue
		}
		val := b[:size]
		b = b[size:]
		switch id {
		case idTrackNum, idCodecID, idCodecPriv:
			if len(tracks) == 0 {
				return nil, nil, bad("a track field outside a track")
			}
			t := &tracks[len(tracks)-1]
			switch id {
			case idTrackNum:
				for _, x := range val {
					t.number = t.number<<8 | uint64(x)
				}
			case idCodecID:
				t.codec = string(val)
			default:
				t.head = val
			}
		case idSimple, idBlock:
			if len(tracks) != 1 {
				return nil, nil, bad("not one track")
			}
			num, k, _ := vint(val, false)
			// the track number, two bytes of time, one of flags
			if k == 0 || len(val) <= k+3 || num != tracks[0].number {
				return nil, nil, bad("block")
			}
			if val[k+2]&0x06 != 0 {
				return nil, nil, bad("laced block")
			}
			p := val[k+3:]
			if len(p) > maxPacket {
				return nil, nil, bad("packet size")
			}
			packets = append(packets, p)
		}
	}
	if len(tracks) != 1 || tracks[0].codec != "A_OPUS" {
		return nil, nil, bad("not one Opus track")
	}
	h := tracks[0].head
	if len(h) != headLen || !bytes.HasPrefix(h, []byte("OpusHead")) || h[9] != 1 || h[18] != 0 {
		return nil, nil, bad("not a mono Opus head")
	}
	if len(packets) == 0 {
		return nil, nil, bad("no audio")
	}
	return h, packets, nil
}

// samples is the length of a packet in 48 kHz samples, from its first bytes (RFC 6716 3.1).
func samples(p []byte) (int64, error) {
	c := p[0] >> 3
	var frame int64
	switch {
	case c < 12:
		frame = [4]int64{480, 960, 1920, 2880}[c&3]
	case c < 16:
		frame = [2]int64{480, 960}[c&1]
	default:
		frame = [4]int64{120, 240, 480, 960}[c&3]
	}
	var count int64
	switch p[0] & 3 {
	case 0:
		count = 1
	case 1, 2:
		count = 2
	default:
		if len(p) < 2 {
			return 0, bad("packet")
		}
		count = int64(p[1] & 63)
	}
	if count == 0 || frame*count > maxSamples {
		return 0, bad("packet length")
	}
	return frame * count, nil
}

var crcTab = func() (t [256]uint32) {
	for i := range t {
		r := uint32(i) << 24
		for range 8 {
			if r&0x80000000 != 0 {
				r = r<<1 ^ 0x04c11db7
			} else {
				r <<= 1
			}
		}
		t[i] = r
	}
	return
}()

// page appends one Ogg page (RFC 3533) holding whole packets; the stream's serial is zero.
func page(out []byte, typ byte, granule int64, seq uint32, packets ...[]byte) []byte {
	var segs []byte
	for _, p := range packets {
		for n := len(p); ; n -= 255 {
			if n < 255 {
				segs = append(segs, byte(n))
				break
			}
			segs = append(segs, 255)
		}
	}
	at := len(out)
	out = append(out, "OggS\x00"...)
	out = append(out, typ)
	out = binary.LittleEndian.AppendUint64(out, uint64(granule))
	out = binary.LittleEndian.AppendUint32(out, 0) // serial
	out = binary.LittleEndian.AppendUint32(out, seq)
	out = binary.LittleEndian.AppendUint32(out, 0) // checksum, filled below
	out = append(out, byte(len(segs)))
	out = append(out, segs...)
	for _, p := range packets {
		out = append(out, p...)
	}
	var crc uint32
	for _, x := range out[at:] {
		crc = crc<<8 ^ crcTab[byte(crc>>24)^x]
	}
	binary.LittleEndian.PutUint32(out[at+22:], crc)
	return out
}

func segments(p []byte) int { return len(p)/255 + 1 }

// Remux copies the Opus packets of a WebM recording into an Ogg Opus stream, without decoding them.
func Remux(webm []byte) ([]byte, error) {
	if len(webm) > MaxInput {
		return nil, ErrTooLarge
	}
	head, packets, err := parse(webm)
	if err != nil {
		return nil, err
	}
	tags := make([]byte, 16) // no vendor, no comments
	copy(tags, "OpusTags")
	out := page(nil, 0x02, 0, 0, head)
	out = page(out, 0, 0, 1, tags)
	var granule int64
	seq := uint32(2)
	for i := 0; i < len(packets); seq++ {
		j, used := i, 0
		for j < len(packets) && j-i < pagePackets && used+segments(packets[j]) <= 255 {
			n, err := samples(packets[j])
			if err != nil {
				return nil, err
			}
			granule += n
			used += segments(packets[j])
			j++
		}
		var typ byte
		if j == len(packets) {
			typ = 0x04
		}
		out = page(out, typ, granule, seq, packets[i:j]...)
		i = j
	}
	return out, nil
}
