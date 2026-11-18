package main

// Vectors of the nearby-contacts feature (auto-lan.json): the pair key, the epoch keys, a beacon with one real slot among
// dummy ones, a probe, an ack, and negative tags (wrong epoch, source or direction). Written from auto-lan.md sections
// 3 and 4, not from the Go code: the implementation's test (internal/v2/lan, vectors_test.go) checks these bytes.

import (
	"bytes"
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
)

var autolanSeeds = &seedLog{}

func alSeed(name string) []byte { return autolanSeeds.get("auto-lan/" + name) }

func alHKDF(ikm, salt []byte, info string) []byte {
	k, err := hkdf.Key(sha256.New, ikm, salt, info, 32)
	must(err)
	return k
}

func alEpochKey(kpair []byte, e uint64, info string) []byte {
	return alHKDF(kpair, binary.BigEndian.AppendUint64(nil, e), info)
}

func alDir(s, r []byte) byte {
	if bytes.Compare(s, r) > 0 {
		return 1
	}
	return 0
}

func alMAC(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

func alSeal(kind, dir byte, tagKey, sealKey, hsS, hsR, n2, plain []byte) []byte {
	tag := alMAC(tagKey, []byte{kind, dir}, n2)[:8]
	aead, err := chacha20poly1305.New(sealKey)
	must(err)
	aad := append(append([]byte{kind, dir}, hsS...), hsR...)
	ct := aead.Seal(nil, n2[:12], plain, aad)
	return append(append(append([]byte{}, n2...), tag...), ct...)
}

func genAutoLan() O {
	privA, privB := alSeed("hs a"), alSeed("hs b")
	pubA, err := curve25519.X25519(privA, curve25519.Basepoint)
	must(err)
	pubB, err := curve25519.X25519(privB, curve25519.Basepoint)
	must(err)
	dh, err := curve25519.X25519(privA, pubB)
	must(err)
	dh2, err := curve25519.X25519(privB, pubA)
	must(err)
	if !bytes.Equal(dh, dh2) {
		panic("dh not symmetric")
	}
	lo, hi := pubA, pubB
	if bytes.Compare(lo, hi) > 0 {
		lo, hi = hi, lo
	}
	kpair := alHKDF(dh, append(append([]byte{}, lo...), hi...), "echofog/autolan/pair")
	e := fixedTime / 600
	kTag, kSeal := alEpochKey(kpair, e, "echofog/autolan/tag"), alEpochKey(kpair, e, "echofog/autolan/seal")
	dirAB, dirBA := alDir(pubA, pubB), alDir(pubB, pubA)

	// beacon A -> B from fe80::1 (IPv6 link-local), slot 3 is real, the others are dummies from seeds
	src16 := make([]byte, 16)
	src16[0], src16[1], src16[15] = 0xfe, 0x80, 0x01
	n := alSeed("beacon n")[:16]
	tag := alMAC(kTag, []byte{0x42, dirAB}, src16, n)[:8]
	real := 3
	var slots [][]byte
	pkt := append([]byte{}, n...)
	for i := 0; i < 8; i++ {
		s := alSeed("dummy slot " + string(rune('0'+i)))[:8]
		if i == real {
			s = tag
		}
		slots = append(slots, s)
		pkt = append(pkt, s...)
	}
	pad := alSeed("beacon pad")[:16]
	pkt = append(pkt, pad...)

	// probe B -> A: echoes the beacon nonce and carries a challenge
	chal := alSeed("challenge")[:16]
	probePlain := make([]byte, 56)
	copy(probePlain, n)
	copy(probePlain[16:], chal)
	n2p := alSeed("probe n2")[:16]
	probe := alSeal(0x50, dirBA, kTag, kSeal, pubB, pubA, n2p, probePlain)

	// ack A -> B: the challenge and two listener ports
	ackPlain := make([]byte, 56)
	copy(ackPlain, chal)
	ackPlain[16] = 2
	binary.BigEndian.PutUint16(ackPlain[17:], 3)
	binary.BigEndian.PutUint16(ackPlain[19:], 9001)
	binary.BigEndian.PutUint16(ackPlain[21:], 3)
	binary.BigEndian.PutUint16(ackPlain[23:], 9002)
	n2a := alSeed("ack n2")[:16]
	ack := alSeal(0x41, dirAB, kTag, kSeal, pubA, pubB, n2a, ackPlain)

	other := append([]byte{}, src16...)
	other[15] = 0x02
	negEpoch := alMAC(alEpochKey(kpair, e+2, "echofog/autolan/tag"), []byte{0x42, dirAB}, src16, n)[:8]
	negSrc := alMAC(kTag, []byte{0x42, dirAB}, other, n)[:8]
	negDir := alMAC(kTag, []byte{0x42, dirBA}, src16, n)[:8]

	var sl []any
	for _, s := range slots {
		sl = append(sl, hx(s))
	}
	return O{
		{"description", "auto-lan.md sections 3 and 4: A and B are two devices; the beacon is sent by A from the IPv6 link-local address fe80::1; slot 3 is the real tag for B, the other slots are dummies"},
		{"seeds", autolanSeeds.o},
		{"pair", O{
			{"hs_a_priv", hx(privA)}, {"hs_b_priv", hx(privB)}, {"hs_a_pub", hx(pubA)}, {"hs_b_pub", hx(pubB)},
			{"dh", hx(dh)}, {"k_pair", hx(kpair)}, {"epoch", e},
			{"k_tag", hx(kTag)}, {"k_seal", hx(kSeal)},
			{"k_tag_prev", hx(alEpochKey(kpair, e-1, "echofog/autolan/tag"))},
			{"k_tag_next", hx(alEpochKey(kpair, e+1, "echofog/autolan/tag"))},
			{"dir_a_to_b", dirAB}, {"dir_b_to_a", dirBA},
		}},
		{"beacon", O{
			{"src_ip16", hx(src16)}, {"n", hx(n)}, {"tag", hx(tag)}, {"slots", sl}, {"real_slot", real},
			{"pad", hx(pad)}, {"packet", hx(pkt)},
		}},
		{"probe", O{{"n2", hx(n2p)}, {"plain", hx(probePlain)}, {"packet", hx(probe)}}},
		{"ack", O{{"n2", hx(n2a)}, {"plain", hx(ackPlain)}, {"packet", hx(ack)}}},
		{"negative", []any{
			O{{"name", "tag of epoch e+2"}, {"tag", hx(negEpoch)}},
			O{{"name", "tag for another source address"}, {"tag", hx(negSrc)}},
			O{{"name", "tag of the other direction"}, {"tag", hx(negDir)}},
		}},
	}
}
