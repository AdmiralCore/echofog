package chatcrypto

import (
	"bytes"
	"crypto/mlkem"
	"testing"

	"golang.org/x/crypto/curve25519"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
)

// FuzzOpenSealedEnvelope: a sealed envelope comes from anyone. Whatever the bytes, opening does
// not panic, and nothing but the sealed plaintext ever comes out.
func FuzzOpenSealedEnvelope(f *testing.F) {
	ikSK := bytes.Repeat([]byte{1}, 32)
	pub, err := curve25519.X25519(ikSK, curve25519.Basepoint)
	if err != nil {
		f.Fatal(err)
	}
	var ik, self [32]byte
	copy(ik[:], pub)
	self[0] = 7
	dk, err := mlkem.NewDecapsulationKey768(bytes.Repeat([]byte{2}, mlkem.SeedSize))
	if err != nil {
		f.Fatal(err)
	}
	kems := []*mlkem.DecapsulationKey768{dk}
	genuine := []byte("inner bytes")
	env, err := SealEnvelope(self, ik, dk.EncapsulationKey().Bytes(), genuine)
	if err != nil {
		f.Fatal(err)
	}
	m, err := chatpb.ParseSealedEnvelope(env)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(env, m.GetTo(), m.GetEph(), m.GetBox(), m.GetKem())
	f.Add([]byte{}, self[:], make([]byte, 32), make([]byte, 16), make([]byte, 1088))
	f.Fuzz(func(t *testing.T, raw, to, eph, box, kem []byte) {
		shaped, err := objects.Marshal(&chatpb.SealedEnvelope{To: to, Eph: eph, Box: box, Kem: kem})
		if err != nil {
			t.Skip()
		}
		for _, in := range [][]byte{raw, shaped} {
			out, err := openWith(ikSK, ik, self, kems, in)
			// the sender is not authenticated here, but only the box of the seed is known to be sealed
			if err == nil && !bytes.Equal(out, genuine) {
				t.Fatalf("opened %q", out)
			}
		}
	})
}

// FuzzPQField: the reserved post-quantum field of a ratchet header. Foreign bytes do not panic the
// decryption; a letter that carries any field within the limit opens, a longer one is not parsed.
func FuzzPQField(f *testing.F) {
	a, b, init, _ := pair(f)
	if _, err := accept(f, b, a, init); err != nil {
		f.Fatal(err)
	}
	m, err := b.c.EncryptPQ(a.device(), []byte("seed"), 9, repeat(0x5a, 64))
	if err != nil {
		f.Fatal(err)
	}
	seed, err := objects.Marshal(m)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(seed, []byte{}, uint32(0))
	f.Add(seed[:len(seed)/2], repeat(1, 1184), uint32(1))
	f.Add([]byte{}, repeat(2, 4096), uint32(1<<31))
	f.Add([]byte{}, repeat(3, 4097), uint32(2))
	f.Fuzz(func(t *testing.T, raw, pq []byte, version uint32) {
		if msg, err := chatpb.ParseSecureMessage(raw); err == nil && len(msg.GetHeader().GetPq()) > 4096 {
			t.Fatalf("a field of %d bytes was parsed", len(msg.GetHeader().GetPq()))
		}
		_, _ = a.c.Decrypt(b.device(), raw)

		m, err := b.c.EncryptPQ(a.device(), []byte("later"), version, pq)
		if err != nil {
			return
		}
		out, err := objects.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		got, err := a.c.Decrypt(b.device(), out)
		if len(pq) > 4096 {
			if err == nil {
				t.Fatalf("a field of %d bytes was taken", len(pq))
			}
			return
		}
		if err != nil || string(got) != "later" {
			t.Fatalf("pq %d bytes, version %d: %q %v", len(pq), version, got, err)
		}
	})
}
