package lan

import (
	"bytes"
	"crypto/rand"
	"testing"
	"time"
)

func TestDirIsAntisymmetric(t *testing.T) {
	a, b := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	if Dir(a, b) == Dir(b, a) {
		t.Fatal("dir must differ by direction")
	}
	if Dir(a, b) != 0 || Dir(b, a) != 1 {
		t.Fatalf("dir(a,b)=%d dir(b,a)=%d", Dir(a, b), Dir(b, a))
	}
}

func TestEpoch(t *testing.T) {
	if Epoch(time.Unix(1_800_000_000, 0)) != 1_800_000_000/EpochSeconds {
		t.Fatal("epoch")
	}
}

func TestPairKeyIsSymmetricAndSeparated(t *testing.T) {
	a, b := newTestKeys(t, 1), newTestKeys(t, 1)
	pa, pb := a.Publics()[0], b.Publics()[0]
	d1, _ := a.DH(pa, pb)
	d2, _ := b.DH(pb, pa)
	k1, k2 := DerivePair(d1, pa, pb), DerivePair(d2, pb, pa)
	if k1 != k2 || k1 == ([32]byte{}) {
		t.Fatal("pair key not symmetric")
	}
	if TagKey(k1, 5) == SealKey(k1, 5) || TagKey(k1, 5) == TagKey(k1, 6) {
		t.Fatal("keys not separated by label or epoch")
	}
}

func TestSealOpenRoundTripAndTamper(t *testing.T) {
	var k [32]byte
	rand.Read(k[:])
	tk, sk := TagKey(k, 1), SealKey(k, 1)
	hsS, hsR := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	var n2 [16]byte
	rand.Read(n2[:])
	var plain [56]byte
	copy(plain[:], "hello")
	p := SealPacket(KindProbe, 1, tk, sk, hsS, hsR, n2, plain)
	got, ok := OpenPacket(KindProbe, 1, tk, sk, hsS, hsR, p[:])
	if !ok || got != plain {
		t.Fatal("round trip failed")
	}
	for i := 0; i < PacketLen; i++ {
		q := p
		q[i] ^= 0x80
		if _, ok := OpenPacket(KindProbe, 1, tk, sk, hsS, hsR, q[:]); ok {
			t.Fatalf("flipped byte %d accepted", i)
		}
	}
	if _, ok := OpenPacket(KindAck, 1, tk, sk, hsS, hsR, p[:]); ok {
		t.Fatal("kind not bound")
	}
	if _, ok := OpenPacket(KindProbe, 0, tk, sk, hsS, hsR, p[:]); ok {
		t.Fatal("direction not bound")
	}
	if _, ok := OpenPacket(KindProbe, 1, tk, sk, hsR, hsS, p[:]); ok {
		t.Fatal("keys not bound")
	}
	if _, ok := OpenPacket(KindProbe, 1, tk, sk, hsS, hsR, p[:95]); ok {
		t.Fatal("short packet accepted")
	}
}

func TestDigits(t *testing.T) {
	d := Digits([]byte("binding-1"))
	if len(d) != 6 || d != Digits([]byte("binding-1")) || d == Digits([]byte("binding-2")) {
		t.Fatalf("digits %q", d)
	}
	for _, c := range d {
		if c < '0' || c > '9' {
			t.Fatalf("non digit in %q", d)
		}
	}
}
