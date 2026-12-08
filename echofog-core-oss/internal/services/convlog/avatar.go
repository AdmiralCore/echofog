package convlog

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/echofog/echofog-core/pkg/api/types"
)

// The pose set of a member (MSG-AVA-1, docs/protocol/v2/avatars-live.md): records of kind avatar that are not
// messages. Each is one pose (a small picture) of its author, in one of six slots; the newest record of a slot wins.
// The receiver judges every limit again, whatever the sender's app did.

// KindAvatar is the kind of a pose record.
const KindAvatar uint32 = 13

// Limits of a pose set (avatars-live.md §2).
const (
	// MaxAvatarPoses is how many poses (slots 0..5) a set has.
	MaxAvatarPoses = 6
	// MaxPoseBytes is the largest picture of one pose: six of them are 252 KiB.
	MaxPoseBytes = 43008
	// MaxAvatarSetBytes is the largest set, a second guard next to MaxPoseBytes.
	MaxAvatarSetBytes = 262144
	// MaxPoseSide is the largest width or height a picture may claim, in pixels.
	MaxPoseSide = 512
	// MaxAvatarEvents is how many pose records of one author a group's log takes.
	MaxAvatarEvents = 64

	avatarVersion = 1
	pfxAva        = "cl/z/" // bc/p/author/slot -> avaRec, bc/n/author -> the count of the author's pose records
)

// ErrBadAvatar reports a pose that breaks a limit of the spec. It is not kept: the event is dropped.
var ErrBadAvatar = errors.New("convlog: bad avatar pose")

// AvatarSet is the poses of one member, by slot (an empty slot has nil).
type AvatarSet struct {
	Poses [MaxAvatarPoses][]byte
}

type avaRec struct {
	Img []byte `json:"i,omitempty"`
	Reg Reg    `json:"r"`
}

// EncodeAvatarBody is the body of a pose event: version, slot, image (empty: takes the pose away).
func EncodeAvatarBody(slot int, img []byte) []byte {
	b := make([]byte, 0, 2+len(img))
	b = append(b, avatarVersion, byte(slot))
	return append(b, img...)
}

// DecodeAvatarBody reads and checks a pose body; an image that is not empty must be a PNG or a WebP of a size within
// the limits.
func DecodeAvatarBody(b []byte) (slot int, img []byte, err error) {
	if len(b) < 2 || b[0] != avatarVersion || int(b[1]) >= MaxAvatarPoses {
		return 0, nil, ErrBadAvatar
	}
	img = b[2:]
	if len(img) > MaxPoseBytes || len(img) > 0 && !poseOK(img) {
		return 0, nil, ErrBadAvatar
	}
	return int(b[1]), img, nil
}

// poseOK reports whether img is a PNG or a WebP whose header says a size of 1..MaxPoseSide on both sides and that does
// not animate by itself: such a picture could flash faster than the three times a second the spec allows.
func poseOK(img []byte) bool {
	w, h, ok := imageSize(img)
	return ok && w >= 1 && h >= 1 && w <= MaxPoseSide && h <= MaxPoseSide && !animated(img)
}

// animated reports whether a PNG has an acTL chunk (APNG) before its first IDAT, or a WebP has the animation flag of
// its VP8X header. It walks the chunk headers of the file only.
func animated(b []byte) bool {
	switch {
	case len(b) >= 30 && string(b[:4]) == "RIFF" && string(b[12:16]) == "VP8X":
		return b[20]&0x02 != 0
	case len(b) >= 8 && bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		for at := 8; at+12 <= len(b); {
			switch string(b[at+4 : at+8]) {
			case "acTL":
				return true
			case "IDAT":
				return false
			}
			n := uint64(binary.BigEndian.Uint32(b[at : at+4]))
			if n > uint64(len(b)) {
				return false
			}
			at += 12 + int(n)
		}
	}
	return false
}

// imageSize reads the size a PNG (IHDR) or a WebP (VP8, VP8L or VP8X) header claims. It reads no pixels.
func imageSize(b []byte) (w, h int, ok bool) {
	switch {
	case len(b) >= 24 && bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		if binary.BigEndian.Uint32(b[8:12]) != 13 || string(b[12:16]) != "IHDR" {
			return 0, 0, false
		}
		pw, ph := binary.BigEndian.Uint32(b[16:20]), binary.BigEndian.Uint32(b[20:24])
		// clamped, so that the int of a 32-bit build cannot wrap
		return int(min(pw, 1<<20)), int(min(ph, 1<<20)), true
	case len(b) >= 30 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		switch string(b[12:16]) {
		case "VP8X":
			return 1 + int(b[24]) | int(b[25])<<8 | int(b[26])<<16, 1 + int(b[27]) | int(b[28])<<8 | int(b[29])<<16, true
		case "VP8L":
			if b[20] != 0x2f {
				return 0, 0, false
			}
			v := binary.LittleEndian.Uint32(b[21:25])
			return int(v&0x3FFF) + 1, int(v>>14&0x3FFF) + 1, true
		case "VP8 ":
			if b[23] != 0x9d || b[24] != 0x01 || b[25] != 0x2a {
				return 0, 0, false
			}
			return int(binary.LittleEndian.Uint16(b[26:28]) & 0x3FFF), int(binary.LittleEndian.Uint16(b[28:30]) & 0x3FFF), true
		}
	}
	return 0, 0, false
}

func avaPoseKey(bc, author string, slot int) []byte {
	return bs(fmt.Sprintf("%s%s/p/%s/%d", pfxAva, bc, author, slot))
}

func avaCountKey(bc, author string) []byte { return bs(fmt.Sprintf("%s%s/n/%s", pfxAva, bc, author)) }

// read is a stored value as this transaction sees it: its own writes first.
func (t *txn) read(k []byte) ([]byte, bool) {
	for i := len(t.sets) - 1; i >= 0; i-- {
		if bytes.Equal(t.sets[i].Key, k) {
			return t.sets[i].Value, true
		}
	}
	raw, err := t.l.st.Get(k)
	return raw, err == nil
}

func (t *txn) applyAvatar(e *Event, author string) error {
	if t.c.Kind != KindGroup {
		return ErrForbidden // a group has poses; a direct conversation shows the ordinary avatar
	}
	slot, img, err := DecodeAvatarBody(e.Body)
	if err != nil {
		return err
	}
	// the author's records are counted, those that lose to a newer one too: the log keeps them all
	n := 0
	if raw, ok := t.read(avaCountKey(t.bc, author)); ok {
		n, _ = strconv.Atoi(string(raw))
	}
	if n >= MaxAvatarEvents {
		return ErrQuota
	}
	total := len(img)
	for s := 0; s < MaxAvatarPoses; s++ {
		if s == slot {
			continue
		}
		if raw, ok := t.read(avaPoseKey(t.bc, author, s)); ok {
			var r avaRec
			if json.Unmarshal(raw, &r) == nil {
				total += len(r.Img)
			}
		}
	}
	if total > MaxAvatarSetBytes {
		return ErrBadAvatar
	}
	t.put(avaCountKey(t.bc, author), []byte(strconv.Itoa(n+1)))
	next := avaRec{Img: append([]byte(nil), img...), Reg: Reg{L: e.Lamport, A: author, N: hex.EncodeToString(e.Lane), S: e.Seq, TS: e.TsMs}}
	if raw, ok := t.read(avaPoseKey(t.bc, author, slot)); ok {
		var cur avaRec
		if json.Unmarshal(raw, &cur) == nil && !next.Reg.after(cur.Reg) {
			return nil // an older record: the newer one stays
		}
	}
	raw, err := json.Marshal(next)
	if err != nil {
		return err
	}
	t.put(avaPoseKey(t.bc, author, slot), raw)
	t.avatar = true
	return nil
}

// AppendAvatarPose sets one pose of this account in a group (an empty image takes it away).
func (l *Log) AppendAvatarPose(c Conv, slot int, img []byte) ([]byte, EventID, error) {
	if c.Kind != KindGroup || slot < 0 || slot >= MaxAvatarPoses {
		return nil, EventID{}, ErrBadAvatar
	}
	return l.Append(c, Draft{Kind: KindAvatar, Body: EncodeAvatarBody(slot, img)})
}

// AvatarSet is the set a member of a group has now (no poses for a member without one).
func (l *Log) AvatarSet(c Conv, author types.PeerID) AvatarSet {
	var s AvatarSet
	l.views.RLock()
	defer l.views.RUnlock()
	bc, a := l.bc(c.ID), peerHex(author)
	for slot := 0; slot < MaxAvatarPoses; slot++ {
		raw, err := l.st.Get(avaPoseKey(bc, a, slot))
		var r avaRec
		if err == nil && json.Unmarshal(raw, &r) == nil && len(r.Img) > 0 {
			s.Poses[slot] = r.Img
		}
	}
	return s
}
