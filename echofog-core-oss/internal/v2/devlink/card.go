package devlink

import (
	"encoding/binary"
	"errors"

	"github.com/echofog/echofog-core/internal/v2/keys"
)

// The card of a device (link.md, "cards"): how the other devices of the same account reach it. A device that only reads
// is in no directory under a name of its own, so it says itself where its letters go:
//
//	"EFDC" | 1 | key length (1) | device key | seq (8) | intro length (2) | link intro (chat/2) | signature
//
// The signature is the device key's over "echofog/device-card/1\x00" and everything before it. The link intro names the
// queue of the device on its mail anchors and carries its prekeys; it has no device list.

const (
	// CardPrefix starts the wire (the metadata of a chat/2 message) that carries a card; base64 of the card follows.
	CardPrefix = "fogd1|"
	// ListPrefix starts the wire that carries a signed device list of the account; base64 of the list follows.
	ListPrefix = "fogd1list|"
	// ContactPrefix starts the wire that carries what a device knows of a contact; the record follows as JSON (sync.md).
	ContactPrefix = "fogd1contact|"
	// MaxDeviceCard bounds a card.
	MaxDeviceCard = 4096

	cardMagic  = "EFDC\x01"
	cardDomain = "echofog/device-card/1\x00"
)

// ErrCard is a card that cannot be read or is not signed by the device it names.
var ErrCard = errors.New("devlink: not a device card")

// DeviceCard is a card as read.
type DeviceCard struct {
	Device keys.AKey
	Seq    uint64
	Intro  []byte
}

// SealDeviceCard makes the card of the device that sign signs for.
func SealDeviceCard(sign func([]byte) ([]byte, error), device keys.AKey, seq uint64, intro []byte) ([]byte, error) {
	if len(device) == 0 || len(device) > 255 || seq == 0 || len(intro) == 0 || len(intro) > MaxDeviceCard {
		return nil, ErrCard
	}
	out := append([]byte(cardMagic), byte(len(device)))
	out = append(out, device...)
	out = binary.BigEndian.AppendUint64(out, seq)
	out = binary.BigEndian.AppendUint16(out, uint16(len(intro)))
	out = append(out, intro...)
	sig, err := sign(append([]byte(cardDomain), out...))
	if err != nil {
		return nil, err
	}
	if out = append(out, sig...); len(out) > MaxDeviceCard {
		return nil, ErrCard
	}
	return out, nil
}

// OpenDeviceCard reads a card and checks its signature. Whether the device belongs to the account is the caller's to say.
func OpenDeviceCard(b []byte) (*DeviceCard, error) {
	if len(b) > MaxDeviceCard || len(b) < len(cardMagic)+1 || string(b[:len(cardMagic)]) != cardMagic {
		return nil, ErrCard
	}
	p := len(cardMagic)
	kl := int(b[p])
	p++
	if len(b) < p+kl+10 {
		return nil, ErrCard
	}
	device, err := keys.Parse(b[p : p+kl])
	if err != nil {
		return nil, ErrCard
	}
	p += kl
	seq := binary.BigEndian.Uint64(b[p:])
	il := int(binary.BigEndian.Uint16(b[p+8:]))
	p += 10
	if seq == 0 || il == 0 || len(b) <= p+il {
		return nil, ErrCard
	}
	signed := append([]byte(cardDomain), b[:p+il]...)
	if keys.Verify(device, signed, b[p+il:]) != nil {
		return nil, ErrCard
	}
	return &DeviceCard{Device: append(keys.AKey(nil), device...), Seq: seq, Intro: append([]byte(nil), b[p:p+il]...)}, nil
}
