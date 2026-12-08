package convlog

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"

	"google.golang.org/protobuf/proto"
)

// The sound set of a group (MSG-SOUNDREACT-1, docs/protocol/v2/soundreact.md): records of kind sound that are not
// messages, each binding one reaction emoji to a short Ogg Opus file. The set is last writer wins per slot, so it is
// the same on every device that holds the same records. The reaction itself is not touched: this file only keeps the
// sounds, the player of the screen decides when to play one.

// KindSound is the kind of a sound set record.
const KindSound uint32 = 12

// Limits of the set.
const (
	// MaxSoundBytes bounds one sound; an event is at most MaxEventSize, so this is well inside it.
	MaxSoundBytes = 48 << 10
	// MaxSoundMs bounds the length of one sound.
	MaxSoundMs = 2000
	// MaxSounds is how many sounds a group holds.
	MaxSounds = 24
	// maxSoundSlots is how many slots a log keeps, taken away or not: the tombstones are bounded too.
	maxSoundSlots = 48
	// oggMaxPages bounds the pages the reader looks at: a file of 48 KiB cannot hold more than this many.
	oggMaxPages = 1 << 12
)

// ErrBadSound reports a sound the receiver does not take.
var ErrBadSound = errors.New("convlog: bad sound")

// Sound is one slot of a group's set.
type Sound struct {
	Emoji string
	Audio []byte
	DurMs int
}

type soundSlot struct {
	Audio []byte `json:"a,omitempty"` // empty: the slot was taken away
	Ms    int    `json:"d,omitempty"`
	Reg   Reg    `json:"r"`
}

type soundPack struct {
	Slots map[string]soundSlot `json:"s"`
}

func soundKey(bc string) []byte { return bs(pfxSound + bc) }

// OggOpusDuration reads the length of an Ogg Opus file in milliseconds from its headers only: the first packet is an
// OpusHead of one or two channels, every page has a correct header, all pages are of one stream, and the last page
// has a granule position; the length is that position minus the pre-skip, at 48 000 samples a second.
func OggOpusDuration(b []byte) (int, error) {
	var (
		preSkip uint16
		serial  uint32
		granule uint64
		pages   int
	)
	for off := 0; off < len(b); pages++ {
		if pages >= oggMaxPages || len(b)-off < 27 {
			return 0, ErrBadSound
		}
		p := b[off:]
		if !bytes.Equal(p[:4], []byte("OggS")) || p[4] != 0 {
			return 0, ErrBadSound
		}
		nseg := int(p[26])
		hdr := 27 + nseg
		if len(p) < hdr {
			return 0, ErrBadSound
		}
		size := 0
		for _, s := range p[27:hdr] {
			size += int(s)
		}
		if len(p) < hdr+size {
			return 0, ErrBadSound
		}
		ser := binary.LittleEndian.Uint32(p[14:18])
		if pages == 0 {
			if p[5]&0x02 == 0 { // the first page begins the stream
				return 0, ErrBadSound
			}
			serial = ser
			head := p[hdr : hdr+size]
			if len(head) < 19 || !bytes.HasPrefix(head, []byte("OpusHead")) || head[8]&0xF0 != 0 || head[9] < 1 || head[9] > 2 {
				return 0, ErrBadSound
			}
			preSkip = binary.LittleEndian.Uint16(head[10:12])
		} else if ser != serial {
			return 0, ErrBadSound // a chained or multiplexed file
		}
		granule = binary.LittleEndian.Uint64(p[6:14])
		off += hdr + size
	}
	if pages < 2 || granule == ^uint64(0) || granule <= uint64(preSkip) {
		return 0, ErrBadSound
	}
	ms := (granule - uint64(preSkip)) * 1000 / 48000
	if ms == 0 || ms > 1<<31 {
		return 0, ErrBadSound
	}
	return int(ms), nil
}

// soundOK checks a file as the receiver does: size, format, length.
func soundOK(audio []byte) (int, error) {
	if len(audio) == 0 || len(audio) > MaxSoundBytes {
		return 0, ErrBadSound
	}
	ms, err := OggOpusDuration(audio)
	if err != nil || ms > MaxSoundMs {
		return 0, ErrBadSound
	}
	return ms, nil
}

// pack is the group's sounds as this transaction sees it.
func (t *txn) soundPack() soundPack {
	k := soundKey(t.bc)
	var cur soundPack
	if raw, err := t.l.st.Get(k); err == nil {
		_ = json.Unmarshal(raw, &cur)
	}
	for _, s := range t.sets {
		if string(s.Key) == string(k) {
			cur = soundPack{}
			_ = json.Unmarshal(s.Value, &cur)
		}
	}
	if cur.Slots == nil {
		cur.Slots = map[string]soundSlot{}
	}
	return cur
}

func (t *txn) applySound(e *Event, author string, rights Rights) error {
	if t.c.Kind != KindGroup || !rights.Manage {
		return ErrForbidden
	}
	var b SoundBody
	if proto.Unmarshal(e.Body, &b) != nil || !validEmoji(b.Emoji) {
		return ErrBadBody
	}
	ms := 0
	if len(b.Audio) > 0 {
		var err error
		if ms, err = soundOK(b.Audio); err != nil {
			return ErrBadBody
		}
	}
	next := soundSlot{Audio: b.Audio, Ms: ms, Reg: Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs}}
	pack := t.soundPack()
	cur, held := pack.Slots[b.Emoji]
	if held && !next.Reg.after(cur.Reg) {
		return nil // an older record of this slot: the newer one stays
	}
	if len(next.Audio) > 0 && !(held && len(cur.Audio) > 0) {
		active := 0
		for _, s := range pack.Slots {
			if len(s.Audio) > 0 {
				active++
			}
		}
		if active >= MaxSounds {
			return ErrBadBody
		}
	}
	if !held && len(pack.Slots) >= maxSoundSlots {
		return ErrBadBody
	}
	pack.Slots[b.Emoji] = next
	raw, err := json.Marshal(pack)
	if err != nil {
		return err
	}
	t.put(soundKey(t.bc), raw)
	return nil
}

// AppendSound sets (empty audio: takes away) the sound of a reaction emoji of a group. Only a member who may manage
// the group is heard, and only a file the receivers take.
func (l *Log) AppendSound(c Conv, emoji string, audio []byte) ([]byte, EventID, error) {
	if c.Kind != KindGroup || !validEmoji(emoji) {
		return nil, EventID{}, ErrBadSound
	}
	if len(audio) > 0 {
		if _, err := soundOK(audio); err != nil {
			return nil, EventID{}, err
		}
	}
	return l.Append(c, Draft{Kind: KindSound, Body: encodeBody(&SoundBody{Emoji: emoji, Audio: audio})})
}

// SoundSet is the sounds of a group, in the order of their emoji.
func (l *Log) SoundSet(c Conv) []Sound {
	l.views.RLock()
	defer l.views.RUnlock()
	raw, err := l.st.Get(soundKey(l.bc(c.ID)))
	var p soundPack
	if err != nil || json.Unmarshal(raw, &p) != nil {
		return nil
	}
	var out []Sound
	for emoji, s := range p.Slots {
		if len(s.Audio) > 0 {
			out = append(out, Sound{Emoji: emoji, Audio: s.Audio, DurMs: s.Ms})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Emoji < out[j].Emoji })
	return out
}
