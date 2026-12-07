package devlink

import (
	"bytes"
	"crypto/rand"
	"testing"

	"golang.org/x/crypto/chacha20poly1305"

	"github.com/echofog/echofog-core/internal/v2/keys"
)

func cardSigner(t testing.TB) *keys.Signer {
	s, err := keys.NewEd25519Signer(bytes.Repeat([]byte{5}, 32))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func goodCard(t testing.TB) []byte {
	s := cardSigner(t)
	sign := func(m []byte) ([]byte, error) { return s.Sign(m), nil }
	card, err := SealDeviceCard(sign, s.Public(), 7, []byte("a link intro"))
	if err != nil {
		t.Fatal(err)
	}
	return card
}

// FuzzOpenDeviceCard: a card is any bytes; with sign set they are what a device signed, so what comes after the
// signature check is fuzzed too.
func FuzzOpenDeviceCard(f *testing.F) {
	good := goodCard(f)
	if _, err := OpenDeviceCard(good); err != nil {
		f.Fatalf("the seed does not open: %v", err)
	}
	f.Add(good, false)
	f.Add(good[:len(good)-64], true)
	f.Add(good[:len(good)-1], false)
	f.Add(append(bytes.Clone(good), 0), false)
	f.Add(append([]byte(cardMagic), 255), true)
	f.Add(make([]byte, MaxDeviceCard+1), true)
	f.Fuzz(func(t *testing.T, b []byte, sign bool) {
		if sign {
			b = append(bytes.Clone(b), cardSigner(t).Sign(append([]byte(cardDomain), b...))...)
		}
		c, err := OpenDeviceCard(b)
		if err != nil {
			return
		}
		if len(b) > MaxDeviceCard || c.Seq == 0 || len(c.Intro) == 0 || len(c.Intro) >= len(b) {
			t.Fatalf("a card of %d bytes was taken: seq %d, intro %d", len(b), c.Seq, len(c.Intro))
		}
	})
}

// FuzzPackageCard: what the main device seals into a link package is read by the new one; the card in it too.
func FuzzPackageCard(f *testing.F) {
	good := pkg()
	good.V, good.Card = 1, goodCard(f)
	s := fuzzSession()
	f.Add([]byte(`{"v":1,"root":"AA==","list":"AA==","card":"RUZEQwE="}`))
	f.Add([]byte(`{"v":1,"card":null}`))
	f.Add([]byte(`{"v":1,"card":"` + string(bytes.Repeat([]byte{'A'}, 1<<14)) + `"}`))
	sealed, err := seal(s, good)
	if err != nil {
		f.Fatal(err)
	}
	if p, err := open(s, sealed); err != nil || len(p.Card) == 0 {
		f.Fatalf("the seed loses the card: %v", err)
	}
	f.Fuzz(func(t *testing.T, plain []byte) {
		aead, err := chacha20poly1305.NewX(s.key)
		if err != nil {
			t.Fatal(err)
		}
		nonce := make([]byte, aead.NonceSize())
		_, _ = rand.Read(nonce)
		p, err := open(s, aead.Seal(nonce, nonce, plain, s.aad))
		if err != nil {
			return
		}
		if c, err := OpenDeviceCard(p.Card); err == nil && len(p.Card) > MaxDeviceCard {
			t.Fatalf("a card of %d bytes was taken: %+v", len(p.Card), c)
		}
	})
}
