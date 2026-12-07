package chatcrypto

import (
	"crypto/cipher"
	"crypto/mlkem"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"golang.org/x/crypto/chacha20poly1305"
	"io"
	"time"

	chatpb "github.com/echofog/echofog-core/internal/v2/chat/pb"
	"github.com/echofog/echofog-core/internal/v2/objects"
	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/hkdf"
)

// SealLabel is the HKDF info prefix of the sealing key (services.md 4.2).
const SealLabel = "echofog/chat2/seal"

// The sealing KEM key of a device changes every SealKEMRotation; the one before it opens envelopes
// for SealKEMKept more (services.md 4.2).
const (
	SealKEMRotation = 30 * 24 * time.Hour
	SealKEMKept     = 60 * 24 * time.Hour
)

// ErrOpen is every failure to open a sealed envelope; one error, one text (AD20).
var ErrOpen = errors.New("chat/2: envelope not opened")

// SealEnvelope seals inner for the recipient (services.md 4.2): a fresh ephemeral X25519 key, an
// ML-KEM-768 encapsulation to sealKEM, the key k = HKDF-SHA256(X25519(eph, ik) || ss,
// info = "echofog/chat2/seal" || eph || ik || SHA-256(kem)) and
// ChaCha20-Poly1305(k, nonce 0, aad = to || eph || kem, inner). to is the recipient's node ID, ik and
// sealKEM the identity key and the sealing key of the recipient's prekeys/2. The result is the
// serialised SealedEnvelope.
//
// The key is used for one box, so the all-zero nonce is never repeated under it.
func SealEnvelope(to, ik [32]byte, sealKEM, inner []byte) ([]byte, error) {
	ek, err := mlkem.NewEncapsulationKey768(sealKEM)
	if err != nil {
		return nil, err
	}
	sk := make([]byte, 32)
	if _, err := io.ReadFull(rand.Reader, sk); err != nil {
		return nil, err
	}
	ss, kemText := ek.Encapsulate()
	return sealWith(sk, to, ik, ss, kemText, inner)
}

// sealWith is SealEnvelope with a given ephemeral key and encapsulation (the vector).
func sealWith(ephSK []byte, to, ik [32]byte, kemShared, kemText, inner []byte) ([]byte, error) {
	eph, err := curve25519.X25519(ephSK, curve25519.Basepoint)
	if err != nil {
		return nil, err
	}
	shared, err := curve25519.X25519(ephSK, ik[:]) // errors on a low-order recipient key
	if err != nil {
		return nil, err
	}
	aead, err := sealAEAD(shared, kemShared, eph, ik[:], kemText)
	if err != nil {
		return nil, err
	}
	box := aead.Seal(nil, make([]byte, chacha20poly1305.NonceSize), inner, sealAAD(to[:], eph, kemText))
	return objects.Marshal(&chatpb.SealedEnvelope{To: to[:], Eph: eph, Box: box, Kem: kemText})
}

func sealAEAD(shared, kemShared, eph, ik, kemText []byte) (cipher.AEAD, error) {
	sum := sha256.Sum256(kemText)
	info := append(append(append([]byte(SealLabel), eph...), ik...), sum[:]...)
	ikm := append(append([]byte(nil), shared...), kemShared...)
	k := make([]byte, chacha20poly1305.KeySize)
	if _, err := io.ReadFull(hkdf.New(sha256.New, ikm, nil, info), k); err != nil {
		return nil, err
	}
	return chacha20poly1305.New(k)
}

func sealAAD(to, eph, kemText []byte) []byte {
	return append(append(append([]byte(nil), to...), eph...), kemText...)
}

// OpenEnvelope opens an envelope addressed to the node ID self with the device's identity key and
// one of its sealing KEM keys. A failure is ErrOpen, unless the keys could not be read or written:
// then it is that error, and the same envelope may open later.
func (c *Crypto) OpenEnvelope(self [32]byte, env []byte) ([]byte, error) {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil, errClosed
	}
	kems, keysErr := c.sealOpeners(c.cfg.Now())
	c.mu.Unlock()
	var inner []byte
	err := c.ikSecret.Use(func(sk []byte) error {
		var err error
		inner, err = openWith(sk, c.ikPub, self, kems, env)
		return err
	})
	if err != nil {
		if keysErr != nil {
			return nil, keysErr
		}
		return nil, ErrOpen
	}
	return inner, nil
}

// openWith opens an envelope with an identity key and the sealing KEM keys to try.
func openWith(ikSK []byte, ikPub, self [32]byte, kems []*mlkem.DecapsulationKey768, env []byte) ([]byte, error) {
	m, err := chatpb.ParseSealedEnvelope(env)
	if err != nil || !equal(m.GetTo(), self[:]) || len(m.GetKem()) != chatpb.KEMCiphertextLen {
		return nil, ErrOpen
	}
	shared, err := curve25519.X25519(ikSK, m.GetEph())
	if err != nil {
		return nil, ErrOpen
	}
	aad := sealAAD(m.GetTo(), m.GetEph(), m.GetKem())
	for _, dk := range kems {
		// a ciphertext made for another key gives another secret, not an error: the box tells
		ss, err := dk.Decapsulate(m.GetKem())
		if err != nil {
			return nil, ErrOpen
		}
		aead, err := sealAEAD(shared, ss, m.GetEph(), ikPub[:], m.GetKem())
		if err != nil {
			return nil, ErrOpen
		}
		if inner, err := aead.Open(nil, make([]byte, chacha20poly1305.NonceSize), m.GetBox(), aad); err == nil {
			return inner, nil
		}
	}
	return nil, ErrOpen
}
