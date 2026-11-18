package main

// Clean-room check of auto-lan.json (auto-lan.md sections 3 and 4): written from the specification text only, with its own
// HKDF (RFC 5869 extract and expand, no crypto/hkdf), not from internal/v2/lan nor from vectors/gen/autolan.go.

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"golang.org/x/crypto/chacha20poly1305"
	"golang.org/x/crypto/curve25519"
)

func rfc5869(ikm, salt []byte, info string) []byte {
	ext := hmac.New(sha256.New, salt)
	ext.Write(ikm)
	prk := ext.Sum(nil)
	exp := hmac.New(sha256.New, prk)
	exp.Write([]byte(info))
	exp.Write([]byte{1}) // one block of 32 bytes is all that is needed
	return exp.Sum(nil)
}

func hm(key []byte, parts ...[]byte) []byte {
	m := hmac.New(sha256.New, key)
	for _, p := range parts {
		m.Write(p)
	}
	return m.Sum(nil)
}

func TestAutoLanVectors(t *testing.T) {
	raw, err := os.ReadFile("../auto-lan.json")
	if err != nil {
		t.Skip("auto-lan.json not present")
	}
	var v struct {
		Pair struct {
			PrivA, PrivB, PubA, PubB, DH, KPair, KTag, KSeal string
			Epoch                                            uint64
		} `json:"pair"`
		Beacon struct {
			Src, N, Tag, Pad, Packet string
			Slots                    []string
			Real                     int `json:"real_slot"`
		} `json:"beacon"`
		Probe struct{ N2, Plain, Packet string } `json:"probe"`
		Ack   struct{ N2, Plain, Packet string } `json:"ack"`
	}
	// the JSON keys differ from the field names: decode into a generic map and read by key
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	get := func(path ...string) string {
		var cur any = m
		for _, p := range path {
			cur = cur.(map[string]any)[p]
		}
		s, _ := cur.(string)
		return s
	}
	h := func(s string) []byte { b, _ := hex.DecodeString(s); return b }
	_ = v
	privA, privB := h(get("pair", "hs_a_priv")), h(get("pair", "hs_b_priv"))
	pubA, _ := curve25519.X25519(privA, curve25519.Basepoint)
	pubB, _ := curve25519.X25519(privB, curve25519.Basepoint)
	dh, _ := curve25519.X25519(privA, pubB)
	lo, hi := pubA, pubB
	if bytes.Compare(lo, hi) > 0 {
		lo, hi = hi, lo
	}
	kp := rfc5869(dh, append(append([]byte{}, lo...), hi...), "echofog/autolan/pair")
	if hex.EncodeToString(kp) != get("pair", "k_pair") {
		t.Fatal("k_pair")
	}
	e := m["pair"].(map[string]any)["epoch"].(float64)
	salt := binary.BigEndian.AppendUint64(nil, uint64(e))
	kt, ks := rfc5869(kp, salt, "echofog/autolan/tag"), rfc5869(kp, salt, "echofog/autolan/seal")
	if hex.EncodeToString(kt) != get("pair", "k_tag") || hex.EncodeToString(ks) != get("pair", "k_seal") {
		t.Fatal("epoch keys")
	}
	dirAB := byte(0)
	if bytes.Compare(pubA, pubB) > 0 {
		dirAB = 1
	}
	tag := hm(kt, []byte{0x42, dirAB}, h(get("beacon", "src_ip16")), h(get("beacon", "n")))[:8]
	if hex.EncodeToString(tag) != get("beacon", "tag") {
		t.Fatal("beacon tag")
	}
	slots := m["beacon"].(map[string]any)["slots"].([]any)
	pkt := h(get("beacon", "n"))
	for i, s := range slots {
		if i == int(m["beacon"].(map[string]any)["real_slot"].(float64)) && s.(string) != hex.EncodeToString(tag) {
			t.Fatal("real slot")
		}
		pkt = append(pkt, h(s.(string))...)
	}
	pkt = append(pkt, h(get("beacon", "pad"))...)
	if hex.EncodeToString(pkt) != get("beacon", "packet") || len(pkt) != 96 {
		t.Fatal("beacon packet")
	}
	seal := func(kind, dir byte, hsS, hsR []byte, sec string) string {
		n2, plain := h(get(sec, "n2")), h(get(sec, "plain"))
		tg := hm(kt, []byte{kind, dir}, n2)[:8]
		a, _ := chacha20poly1305.New(ks)
		ct := a.Seal(nil, n2[:12], plain, append(append([]byte{kind, dir}, hsS...), hsR...))
		return hex.EncodeToString(append(append(append([]byte{}, n2...), tg...), ct...))
	}
	if seal(0x50, 1-dirAB, pubB, pubA, "probe") != get("probe", "packet") {
		t.Fatal("probe")
	}
	if seal(0x41, dirAB, pubA, pubB, "ack") != get("ack", "packet") {
		t.Fatal("ack")
	}
}
