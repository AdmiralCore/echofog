package chatcrypto

import (
	"bytes"
	"crypto/mlkem"
	"errors"
	"testing"
	"time"

	"golang.org/x/crypto/curve25519"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// The vector chat2_seal: the sealing key and the box are the bytes of the spec.
func TestSealVector(t *testing.T) {
	var v map[string]string
	vector(t, "chat2_seal", &v)
	var to, ik [32]byte
	copy(to[:], hexBytes(t, v["to"]))
	copy(ik[:], hexBytes(t, v["recipient_ik"]))
	dk, err := mlkem.NewDecapsulationKey768(hexBytes(t, v["seal_kem_seed"]))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(dk.EncapsulationKey().Bytes(), hexBytes(t, v["recipient_seal_kem"])) {
		t.Fatal("the sealing KEM key differs from the vector")
	}
	got, err := sealWith(hexBytes(t, v["eph_sk"]), to, ik, hexBytes(t, v["kem_shared"]), hexBytes(t, v["kem"]), hexBytes(t, v["inner"]))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, hexBytes(t, v["SealedEnvelope"])) {
		t.Fatalf("sealed envelope differs from the vector:\n got %x\nwant %x", got, hexBytes(t, v["SealedEnvelope"]))
	}
	inner, err := openWith(hexBytes(t, v["recipient_ik_sk"]), ik, to, []*mlkem.DecapsulationKey768{dk}, got)
	if err != nil || !bytes.Equal(inner, hexBytes(t, v["inner"])) {
		t.Fatalf("the vector envelope does not open: %v", err)
	}
}

func TestSealOpenRoundTrip(t *testing.T) {
	clock := newClock()
	b := newUser(t, clock)
	p := b.bundle()
	var ik [32]byte
	pb := publicBundle(p)
	copy(ik[:], pb.IdentityKey[:])
	to := b.node()

	kem := p.Body.GetSealKem()
	env, err := SealEnvelope(to, ik, kem, []byte("inner bytes"))
	if err != nil {
		t.Fatal(err)
	}
	// nothing but to, eph, box and kem is in the serialised envelope
	m, err := chatpb.ParseSealedEnvelope(env)
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := objects.Marshal(&chatpb.SealedEnvelope{To: m.To, Eph: m.Eph, Box: m.Box, Kem: m.Kem}); !bytes.Equal(again, env) {
		t.Fatal("the envelope carries more than to, eph, box and kem")
	}
	// the KEM ciphertext costs 1091 bytes: 1088 and the head of the field
	if len(m.Kem) != chatpb.KEMCiphertextLen || len(env) != 34+34+2+len("inner bytes")+chatpb.BoxTag+3+chatpb.KEMCiphertextLen {
		t.Fatalf("envelope of %d bytes, kem of %d", len(env), len(m.Kem))
	}
	if !bytes.Equal(m.To, to[:]) || len(m.Box) != len("inner bytes")+chatpb.BoxTag {
		t.Fatalf("to/box: %x %d", m.To, len(m.Box))
	}
	got, err := b.c.OpenEnvelope(to, env)
	if err != nil || string(got) != "inner bytes" {
		t.Fatalf("%q %v", got, err)
	}

	// a fresh ephemeral key each time
	env2, _ := SealEnvelope(to, ik, kem, []byte("inner bytes"))
	m2, _ := chatpb.ParseSealedEnvelope(env2)
	if bytes.Equal(m.Eph, m2.Eph) || bytes.Equal(m.Box, m2.Box) {
		t.Fatal("two envelopes share an ephemeral key")
	}
}

func TestOpenEnvelopeRefusals(t *testing.T) {
	clock := newClock()
	b, other := newUser(t, clock), newUser(t, clock)
	var ik [32]byte
	p := b.bundle()
	pb := publicBundle(p)
	copy(ik[:], pb.IdentityKey[:])
	to := b.node()
	env, _ := SealEnvelope(to, ik, p.Body.GetSealKem(), []byte("secret"))
	m, _ := chatpb.ParseSealedEnvelope(env)

	mut := func(f func(e *chatpb.SealedEnvelope)) []byte {
		e := &chatpb.SealedEnvelope{To: m.To, Eph: m.Eph, Box: m.Box, Kem: m.Kem}
		f(e)
		out, _ := objects.Marshal(e)
		return out
	}
	flip := func(x []byte) []byte { x = append([]byte(nil), x...); x[0] ^= 1; return x }
	cases := map[string][]byte{
		"garbage":            {1, 2, 3},
		"another recipient":  mut(func(e *chatpb.SealedEnvelope) { e.To = flip(e.To) }),
		"bent ephemeral key": mut(func(e *chatpb.SealedEnvelope) { e.Eph = flip(e.Eph) }),
		"bent box":           mut(func(e *chatpb.SealedEnvelope) { e.Box = flip(e.Box) }),
		"zero ephemeral key": mut(func(e *chatpb.SealedEnvelope) { e.Eph = make([]byte, 32) }),
		"no kem":             mut(func(e *chatpb.SealedEnvelope) { e.Kem = nil }),
		"bent kem":           mut(func(e *chatpb.SealedEnvelope) { e.Kem = flip(e.Kem) }),
	}
	var want string
	for name, in := range cases {
		_, err := b.c.OpenEnvelope(to, in)
		if !errors.Is(err, ErrOpen) {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if want == "" {
			want = err.Error()
		} else if err.Error() != want {
			t.Errorf("%s: %q differs from %q", name, err.Error(), want)
		}
	}
	// another device cannot open it, and an envelope for another node ID is not accepted
	if _, err := other.c.OpenEnvelope(to, env); !errors.Is(err, ErrOpen) {
		t.Errorf("another device opened it: %v", err)
	}
	if _, err := b.c.OpenEnvelope(other.node(), env); !errors.Is(err, ErrOpen) {
		t.Errorf("an envelope addressed to somebody else: %v", err)
	}
	_ = curve25519.Basepoint
}

// The box opens with both secrets of the recipient and with neither of them alone.
func TestAnEnvelopeNeedsBothSecrets(t *testing.T) {
	clock := newClock()
	b, other := newUser(t, clock), newUser(t, clock)
	mine, theirs := b.bundle(), other.bundle()
	ik := publicBundle(mine).IdentityKey
	otherIK := publicBundle(theirs).IdentityKey
	to := b.node()
	for name, c := range map[string]struct {
		ik  [32]byte
		kem []byte
	}{
		"another identity key": {otherIK, mine.Body.GetSealKem()},
		"another KEM key":      {ik, theirs.Body.GetSealKem()},
	} {
		env, err := SealEnvelope(to, c.ik, c.kem, []byte("secret"))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := b.c.OpenEnvelope(to, env); !errors.Is(err, ErrOpen) {
			t.Errorf("%s: opened: %v", name, err)
		}
	}
	// the right KEM keys with a wrong X25519 secret
	env, err := SealEnvelope(to, ik, mine.Body.GetSealKem(), []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	b.c.mu.Lock()
	kems, err := b.c.sealOpeners(clock.Now())
	b.c.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	wrong := bytes.Repeat([]byte{7}, 32)
	if _, err := openWith(wrong, ik, to, kems, env); !errors.Is(err, ErrOpen) {
		t.Errorf("opened with a wrong X25519 secret: %v", err)
	}
	if _, err := SealEnvelope(to, ik, nil, []byte("secret")); err == nil {
		t.Error("sealed without a KEM key")
	}
}

// The sealing KEM key changes every 30 days; the one before it opens for 60 days more and no longer.
func TestTheSealingKeyRotatesAndTheOldOneEnds(t *testing.T) {
	clock := newClock()
	b := newUser(t, clock)
	to := b.node()
	old := b.bundle()
	ik := publicBundle(old).IdentityKey
	env, err := SealEnvelope(to, ik, old.Body.GetSealKem(), []byte("sealed to the first key"))
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(SealKEMRotation - time.Hour)
	if got := b.bundle().Body.GetSealKem(); !bytes.Equal(got, old.Body.GetSealKem()) {
		t.Fatal("the key changed before its time")
	}
	clock.Advance(2 * time.Hour)
	if got := b.bundle().Body.GetSealKem(); bytes.Equal(got, old.Body.GetSealKem()) {
		t.Fatal("the key did not change")
	}
	clock.Advance(SealKEMKept - time.Hour)
	if _, err := b.c.OpenEnvelope(to, env); err != nil {
		t.Fatalf("the old key within its 60 days: %v", err)
	}
	b.close()
	b.open() // what is kept is kept over a restart
	if _, err := b.c.OpenEnvelope(to, env); err != nil {
		t.Fatalf("after a restart: %v", err)
	}
	clock.Advance(2 * time.Hour)
	if _, err := b.c.OpenEnvelope(to, env); !errors.Is(err, ErrOpen) {
		t.Fatalf("the old key after its 60 days: %v", err)
	}
}

// fullKV reads but does not write: the disk on the day of a rotation.
type fullKV struct{ store.KV }

var errFull = errors.New("disk full")

func (fullKV) Put([]byte, []byte) error { return errFull }

// A new sealing key that cannot be written is not a refusal: what is kept still opens, and what does
// not open is not called unopenable while the keys cannot be kept.
func TestARotationThatCannotBeWrittenKeepsTheOldKeys(t *testing.T) {
	clock := newClock()
	b := newUser(t, clock)
	to := b.node()
	old := b.bundle()
	env, err := SealEnvelope(to, publicBundle(old).IdentityKey, old.Body.GetSealKem(), []byte("sealed before"))
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(SealKEMRotation + time.Hour)
	kv := b.c.keysKV
	b.c.keysKV = fullKV{kv}
	if _, err := b.c.OpenEnvelope(to, env); err != nil {
		t.Fatalf("the kept key: %v", err)
	}
	bad := append([]byte(nil), env...)
	bad[len(bad)-1] ^= 1
	if _, err := b.c.OpenEnvelope(to, bad); err == nil || errors.Is(err, ErrOpen) {
		t.Fatalf("while the keys cannot be written: %v", err)
	}
	b.c.keysKV = kv
	if _, err := b.c.OpenEnvelope(to, bad); !errors.Is(err, ErrOpen) {
		t.Fatalf("once they can: %v", err)
	}
}
