package lan

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"fmt"
	"io"
	"time"

	"golang.org/x/crypto/chacha20poly1305"
)

// Packet kinds. They are inside HMAC and AEAD inputs only, never on the wire (§3.1).
const (
	KindBeacon byte = 0x42
	KindProbe  byte = 0x50
	KindAck    byte = 0x41
)

// LabelDigits is the HKDF info of the 6-digit meeting check (§11.2).
const LabelDigits = "echofog/autolan/digits"

func hkdf32(ikm, salt []byte, info string) [32]byte {
	k, err := hkdf.Key(sha256.New, ikm, salt, info, 32)
	if err != nil { // only an impossible length can fail
		panic("lan: hkdf: " + err.Error())
	}
	var out [32]byte
	copy(out[:], k)
	return out
}

// DerivePair makes K_pair from the X25519 secret and the two hs public keys (§3.2). The order of
// the keys does not matter: both ends get the same value.
func DerivePair(dh, hsA, hsB []byte) [32]byte {
	lo, hi := hsA, hsB
	if bytes.Compare(lo, hi) > 0 {
		lo, hi = hi, lo
	}
	salt := make([]byte, 0, len(lo)+len(hi))
	salt = append(append(salt, lo...), hi...)
	return hkdf32(dh, salt, LabelPair)
}

func epochSalt(epoch uint64) []byte { return binary.BigEndian.AppendUint64(nil, epoch) }

// TagKey is K_tag_e (§3.2).
func TagKey(pair [32]byte, epoch uint64) [32]byte { return hkdf32(pair[:], epochSalt(epoch), LabelTag) }

// SealKey is K_seal_e (§3.2).
func SealKey(pair [32]byte, epoch uint64) [32]byte {
	return hkdf32(pair[:], epochSalt(epoch), LabelSeal)
}

// Dir is the direction byte of a datagram sent by the owner of hs key sender to the owner of receiver (§3.2).
func Dir(sender, receiver []byte) byte {
	if bytes.Compare(sender, receiver) > 0 {
		return 1
	}
	return 0
}

// Epoch is floor(unix_time / 600) (§2).
func Epoch(t time.Time) uint64 { return uint64(t.Unix() / EpochSeconds) }

func mac(key [32]byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key[:])
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

// BeaconTag is one slot of a beacon: HMAC(K_tag_e, 0x42 ‖ dir ‖ src_ip16 ‖ n)[0:8] (§4.1).
func BeaconTag(tagKey [32]byte, dir byte, src16 [16]byte, n [16]byte) [8]byte {
	var t [8]byte
	copy(t[:], mac(tagKey, []byte{KindBeacon, dir}, src16[:], n[:]))
	return t
}

// AssembleBeacon lays out n ‖ slots ‖ pad (§4.1).
func AssembleBeacon(n [16]byte, slots [SlotsPerBeacon][8]byte, pad [16]byte) [PacketLen]byte {
	var p [PacketLen]byte
	copy(p[:16], n[:])
	for i, s := range slots {
		copy(p[16+8*i:], s[:])
	}
	copy(p[16+8*SlotsPerBeacon:], pad[:])
	return p
}

func aad(kind, dir byte, hsS, hsR []byte) []byte {
	b := make([]byte, 0, 2+len(hsS)+len(hsR))
	return append(append(append(b, kind, dir), hsS...), hsR...)
}

// SealPacket builds a probe or an ack: n2 ‖ tag ‖ AEAD(plain) (§4.2). hsS and hsR are the hs public
// keys of the sender and the receiver of this datagram.
func SealPacket(kind, dir byte, tagKey, sealKey [32]byte, hsS, hsR []byte, n2 [16]byte, plain [56]byte) [PacketLen]byte {
	var p [PacketLen]byte
	copy(p[:16], n2[:])
	copy(p[16:24], mac(tagKey, []byte{kind, dir}, n2[:]))
	aead, err := chacha20poly1305.New(sealKey[:])
	if err != nil {
		panic("lan: aead: " + err.Error())
	}
	ct := aead.Seal(nil, n2[:12], plain[:], aad(kind, dir, hsS, hsR))
	copy(p[24:], ct)
	return p
}

// OpenPacket checks the tag, then opens the AEAD. It never reveals which of the two failed.
func OpenPacket(kind, dir byte, tagKey, sealKey [32]byte, hsS, hsR []byte, pkt []byte) ([56]byte, bool) {
	var plain [56]byte
	if len(pkt) != PacketLen {
		return plain, false
	}
	want := mac(tagKey, []byte{kind, dir}, pkt[:16])
	if subtle.ConstantTimeCompare(want[:8], pkt[16:24]) != 1 {
		return plain, false
	}
	aead, err := chacha20poly1305.New(sealKey[:])
	if err != nil {
		return plain, false
	}
	pt, err := aead.Open(nil, pkt[:12], pkt[24:], aad(kind, dir, hsS, hsR))
	if err != nil || len(pt) != 56 {
		return plain, false
	}
	copy(plain[:], pt)
	return plain, true
}

// Digits is the 6-digit check both ends show after the redemption (§11.2).
func Digits(binding []byte) string {
	k := hkdf32(binding, nil, LabelDigits)
	return fmt.Sprintf("%06d", binary.BigEndian.Uint32(k[:4])%1_000_000)
}

func randUint64(r io.Reader) uint64 {
	var b [8]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		panic("lan: randomness: " + err.Error())
	}
	return binary.BigEndian.Uint64(b[:])
}

// randDuration is uniform in [lo, hi].
func randDuration(r io.Reader, lo, hi time.Duration) time.Duration {
	if hi <= lo {
		return lo
	}
	return lo + time.Duration(randUint64(r)%uint64(hi-lo+1))
}

// Interval is the time to the next beacon tick: 5–15 s while boosted (the first 60 s after start,
// a network change or a window focus), otherwise 30 s ± 20 % (§7.1).
func Interval(r io.Reader, boosted bool) time.Duration {
	if boosted {
		return randDuration(r, 5*time.Second, 15*time.Second)
	}
	return randDuration(r, 24*time.Second, 36*time.Second)
}
