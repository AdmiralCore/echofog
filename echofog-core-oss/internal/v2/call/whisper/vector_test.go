package whisper

import (
	"bytes"
	"crypto/ecdh"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"
	"time"
)

// The vector of vwhisper.md §3 and §5: fixed inputs, the bytes of an offer, a unit and the end marker. A second
// implementation checks itself against docs/protocol/v2/vectors/vwhisper.json; the copy in testdata is checked
// against the spec's.

const (
	vectorSpec = "../../../../../docs/protocol/v2/vectors/vwhisper.json"
	vectorCopy = "testdata/vwhisper.json"
)

type vector struct {
	Note       string `json:"note"`
	CallID     string `json:"call_id"`
	Whisperer  string `json:"whisperer_device"`
	Target     string `json:"target_device"`
	TargetWKSk string `json:"target_wk_private"`
	TargetWK   string `json:"target_wk_public"`
	EphPrivate string `json:"eph_private"`
	WID        string `json:"wid"`
	K          string `json:"pair_key"`
	Nonce      string `json:"seal_nonce"`
	Epoch      uint64 `json:"epoch"`
	TMillis    int64  `json:"t_ms"`
	Opus       string `json:"opus_frame"`
	Offer      string `json:"offer"`
	Unit0      string `json:"unit_seq0"`
	End        string `json:"end_unit_seq1"`
}

func fixed(n int, b byte) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b + byte(i)
	}
	return out
}

func build(t *testing.T) vector {
	t.Helper()
	wkPriv, err := ecdh.X25519().NewPrivateKey(fixed(32, 0x10))
	if err != nil {
		t.Fatal(err)
	}
	eph, err := ecdh.X25519().NewPrivateKey(fixed(32, 0x50))
	if err != nil {
		t.Fatal(err)
	}
	v := vector{
		Note:       "vwhisper.md §3, §5: whisperer 0xA1.. to target 0xB0.., one offer, the first unit and the end marker",
		CallID:     "call-vector-1",
		Whisperer:  hex.EncodeToString(bytes.Repeat([]byte{0xA1}, 32)),
		Target:     hex.EncodeToString(bytes.Repeat([]byte{0xB0}, 32)),
		TargetWKSk: hex.EncodeToString(fixed(32, 0x10)),
		TargetWK:   hex.EncodeToString(wkPriv.PublicKey().Bytes()),
		EphPrivate: hex.EncodeToString(fixed(32, 0x50)),
		WID:        hex.EncodeToString(fixed(8, 0x70)),
		K:          hex.EncodeToString(fixed(32, 0x80)),
		Nonce:      hex.EncodeToString(fixed(12, 0xA0)),
		Epoch:      7,
		TMillis:    1_800_000_000_000,
		Opus:       hex.EncodeToString(fixed(60, 0x01)),
	}
	var wid [8]byte
	var k [32]byte
	var nonce [12]byte
	copy(wid[:], fixed(8, 0x70))
	copy(k[:], fixed(32, 0x80))
	copy(nonce[:], fixed(12, 0xA0))
	p := Params{CallID: v.CallID, Whisperer: [32]byte(bytes.Repeat([]byte{0xA1}, 32)), Target: [32]byte(bytes.Repeat([]byte{0xB0}, 32)),
		TargetWK: wkPriv.PublicKey().Bytes(), Epoch: v.Epoch, Now: time.UnixMilli(v.TMillis)}
	s, err := newSender(p, eph, wid, k, nonce)
	if err != nil {
		t.Fatal(err)
	}
	u0, err := s.Frame(fixed(60, 0x01))
	if err != nil {
		t.Fatal(err)
	}
	v.Offer, v.Unit0, v.End = hex.EncodeToString(s.Offer()), hex.EncodeToString(u0), hex.EncodeToString(s.End())
	return v
}

func TestVectorMatchesTheFile(t *testing.T) {
	v := build(t)
	enc, _ := json.MarshalIndent(v, "", "  ")
	enc = append(enc, '\n')
	if os.Getenv("WHISPER_VECTOR_UPDATE") == "1" {
		for _, p := range []string{vectorSpec, vectorCopy} {
			if err := os.MkdirAll(p[:len(p)-len("vwhisper.json")], 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, enc, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	cp, err := os.ReadFile(vectorCopy)
	if err != nil {
		t.Fatalf("the vector copy is missing: %v (WHISPER_VECTOR_UPDATE=1 writes it)", err)
	}
	if !sameText(cp, enc) {
		t.Fatal("the vector in testdata is not what the code makes")
	}
	if spec, err := os.ReadFile(vectorSpec); err == nil && !sameText(spec, cp) {
		t.Fatal("the copy of the vector in testdata differs from the spec's")
	}
}

// The vector opens at a receiver that holds the target's key, so a second implementation can be checked both ways.
func TestVectorOpensAtTheTarget(t *testing.T) {
	var v vector
	raw, err := os.ReadFile(vectorCopy)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	key, _ := ecdh.X25519().NewPrivateKey(mustHex(t, v.TargetWKSk))
	clk := &fclock{t: time.UnixMilli(v.TMillis)}
	var got [][]byte
	ended := false
	r := NewReceiver(Config{Self: [32]byte(mustHex(t, v.Target)), CallID: func() string { return v.CallID }, Key: func() *ecdh.PrivateKey { return key },
		Epoch: func() uint64 { return v.Epoch }, Now: clk.Now, Admit: func([32]byte) bool { return true },
		OnFrame: func(_ [32]byte, _ [8]byte, o []byte) { got = append(got, o) }, OnEnd: func(Event) { ended = true }})
	peer := [32]byte(mustHex(t, v.Whisperer))
	r.Handle(peer, mustHex(t, v.Offer))
	r.Handle(peer, mustHex(t, v.Unit0))
	r.Handle(peer, mustHex(t, v.End))
	if len(got) != 1 || !bytes.Equal(got[0], mustHex(t, v.Opus)) || !ended {
		t.Fatalf("frames = %d, ended = %v", len(got), ended)
	}
}

func mustHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// FuzzHandle feeds the receiver arbitrary datagrams from arbitrary peers: it must neither panic nor
// let anything through that is not an authenticated whisper of this key.
func FuzzHandle(f *testing.F) {
	key, _ := NewWhisperKey()
	self := dev(0xB0)
	clk := &fclock{t: time.Unix(1_800_000_000, 0)}
	s, _ := NewSender(Params{CallID: "c", Whisperer: dev(0xA1), Target: self, TargetWK: key.PublicKey().Bytes(), Epoch: 1, Now: clk.Now()})
	u, _ := s.Frame([]byte("opus"))
	f.Add(byte(0xA1), s.Offer())
	f.Add(byte(0xA1), u)
	f.Add(byte(0xA1), s.End())
	f.Add(byte(0), []byte{})
	f.Add(byte(1), bytes.Repeat([]byte{0xff}, 150))
	f.Add(byte(2), append([]byte{KindUnit}, make([]byte, 149)...))
	f.Fuzz(func(t *testing.T, peer byte, payload []byte) {
		played := 0
		r := NewReceiver(Config{Self: self, CallID: func() string { return "c" }, Key: func() *ecdh.PrivateKey { return key },
			Epoch: func() uint64 { return 1 }, Now: clk.Now, Admit: func([32]byte) bool { return true },
			OnFrame: func([32]byte, [8]byte, []byte) { played++ }})
		r.Handle(dev(peer), payload)
		r.Handle(dev(peer), payload)
		r.Tick()
		if played > 0 { // one datagram alone, with no accepted offer before it, never plays
			t.Fatalf("a lone datagram played audio")
		}
		r.EndAll()
	})
}

// sameText compares two files as text: the same lines, whatever the line endings of the checkout (a Windows
// checkout with core.autocrlf turns the file under docs/ into CRLF while the copy in testdata stays LF).
func sameText(a, b []byte) bool {
	norm := func(x []byte) []byte { return bytes.TrimSpace(bytes.ReplaceAll(x, []byte{13, 10}, []byte{10})) }
	return bytes.Equal(norm(a), norm(b))
}

func TestSameTextIgnoresLineEndings(t *testing.T) {
	lf := []byte("{" + "\n" + "  a: 1" + "\n" + "}" + "\n")
	crlf := []byte("{" + "\r\n" + "  a: 1" + "\r\n" + "}" + "\r\n")
	if !sameText(lf, crlf) {
		t.Fatal("a CRLF checkout of the same file is a different text")
	}
	if sameText(lf, []byte("{"+"\n"+"  a: 2"+"\n"+"}"+"\n")) {
		t.Fatal("different texts compared equal")
	}
}
