package identity

// The record of one device for one other device of its account (echofog/own-devices/1, link.md "cards"). Everything
// about it comes from the secret the two device keys share, not from the account key: a device that was removed holds
// the account key still, and can neither read such a record, nor find it, nor write over it.

import (
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"crypto/sha512"
	"errors"

	"filippo.io/edwards25519"
	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/secret"
)

var errOwnRecord = errors.New("identity: not a record for this device")

// shared is the X25519 secret of the two device keys (the Ed25519 keys in their Montgomery form).
func (d *Device) shared(other keys.AKey) (out []byte, err error) {
	if other.Alg() != keys.Ed25519 {
		return nil, errOwnRecord
	}
	point, err := new(edwards25519.Point).SetBytes(other.Key())
	if err != nil {
		return nil, errOwnRecord
	}
	pub, err := ecdh.X25519().NewPublicKey(point.BytesMontgomery())
	if err != nil {
		return nil, errOwnRecord
	}
	err = d.seed.Use(func(seed []byte) error {
		h := sha512.Sum512(seed)
		defer secret.Wipe(h[:])
		priv, err := ecdh.X25519().NewPrivateKey(h[:32])
		if err != nil {
			return err
		}
		out, err = priv.ECDH(pub)
		return err
	})
	return out, err
}

// ownRecordKeys are the signer and the sealing key of the record the device from leaves for the device to; one of the
// two is this device.
func (d *Device) ownRecordKeys(account [32]byte, from, to keys.AKey) (*keys.Signer, []byte, error) {
	other := to
	if !from.Equal(d.Public()) {
		other = from
	}
	shared, err := d.shared(other)
	if err != nil {
		return nil, nil, err
	}
	defer secret.Wipe(shared)
	info := objects.LabelOwnDevices + "\x00" + string(account[:]) + string(from) + string(to)
	both, err := hkdf.Key(sha256.New, shared, nil, info, 64)
	if err != nil {
		return nil, nil, err
	}
	defer secret.Wipe(both[:32])
	signer, err := keys.NewEd25519Signer(both[:32])
	if err != nil {
		return nil, nil, err
	}
	return signer, both[32:], nil
}

// OwnRecordID is the signer under which this device looks for the record the device from left for it.
func (d *Device) OwnRecordID(account [32]byte, from keys.AKey) ([32]byte, error) {
	signer, key, err := d.ownRecordKeys(account, from, d.Public())
	if err != nil {
		return [32]byte{}, err
	}
	secret.Wipe(key)
	return signer.Public().ID(), nil
}

// SealOwnRecord makes the record that holds card, the card of this device, for the device to.
func (d *Device) SealOwnRecord(account [32]byte, to keys.AKey, card []byte, seq, notAfter uint64) ([]byte, error) {
	signer, key, err := d.ownRecordKeys(account, d.Public(), to)
	if err != nil {
		return nil, err
	}
	defer secret.Wipe(key)
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	body, err := objects.Marshal(&pb.OwnRecord{Sealed: aead.Seal(nonce, nonce, card, nil)})
	if err != nil {
		return nil, err
	}
	return objects.Seal(objects.LabelOwnDevices, signer, seq, notAfter, body)
}

// OpenOwnRecord is the card in the record the device from left for this one.
func (d *Device) OpenOwnRecord(account [32]byte, from keys.AKey, env *objects.Envelope) ([]byte, error) {
	signer, key, err := d.ownRecordKeys(account, from, d.Public())
	if err != nil {
		return nil, err
	}
	defer secret.Wipe(key)
	var body pb.OwnRecord
	if env.Label != objects.LabelOwnDevices || env.SignerID() != signer.Public().ID() || proto.Unmarshal(env.Body, &body) != nil {
		return nil, errOwnRecord
	}
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	sealed := body.GetSealed()
	if len(sealed) < aead.NonceSize() {
		return nil, errOwnRecord
	}
	card, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], nil)
	if err != nil {
		return nil, errOwnRecord
	}
	return card, nil
}
