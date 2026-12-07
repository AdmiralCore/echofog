package punch

import (
	crand "crypto/rand"
	"encoding/binary"
	"hash/crc32"
)

// STUN (RFC 5389) and ICE (RFC 8445) numbers of a connectivity check as a browser sends it.
const (
	stunBindingRequest   = 0x0001
	stunMagic            = 0x2112a442
	stunUsername         = 0x0006
	stunMessageIntegrity = 0x0008
	stunPriority         = 0x0024
	stunUseCandidate     = 0x0025
	stunFingerprint      = 0x8028
	stunICEControlling   = 0x802a
	stunNetworkInfo      = 0xc057
	stunFingerprintXOR   = 0x5354554e
)

// stunCheck makes one datagram that opens a NAT: a STUN Binding Request that looks like a WebRTC connectivity
// check. Nobody answers it and nothing is read from it: the peer drops it as it drops any datagram that is not
// noise3, so every value in it is random. Only the framing and the FINGERPRINT are real.
func (e *Engine) stunCheck() []byte {
	random := func(n int) []byte {
		b := make([]byte, n)
		_, _ = crand.Read(b)
		return b
	}
	b := make([]byte, 20, 128)
	binary.BigEndian.PutUint16(b, stunBindingRequest)
	binary.BigEndian.PutUint32(b[4:], stunMagic)
	copy(b[8:20], random(12)) // transaction ID
	attr := func(typ uint16, v []byte) {
		b = binary.BigEndian.AppendUint16(b, typ)
		b = binary.BigEndian.AppendUint16(b, uint16(len(v)))
		b = append(b, v...)
		b = append(b, make([]byte, -len(v)&3)...)
	}
	const ice = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+/"
	user := random(9) // two 4-character fragments
	for i := range user {
		user[i] = ice[user[i]&63]
	}
	user[4] = ':'
	attr(stunUsername, user)
	if e.cfg.Rand(2) == 1 {
		attr(stunNetworkInfo, []byte{0, 1, 0, 10})
	}
	attr(stunICEControlling, random(8))
	if e.cfg.Rand(2) == 1 {
		attr(stunUseCandidate, nil)
	}
	attr(stunPriority, []byte{0x6e, 0x7f, 0x1e, 0xff})
	attr(stunMessageIntegrity, random(20))
	binary.BigEndian.PutUint16(b[2:], uint16(len(b)-20+8)) // the length counts the FINGERPRINT to come
	attr(stunFingerprint, binary.BigEndian.AppendUint32(nil, crc32.ChecksumIEEE(b)^stunFingerprintXOR))
	return b
}
