package identity

// The record of one device for the other devices of its account (echofog/own-devices/1, link.md "cards"). Both keys come
// from the account key: the key that signs the record, one for each device, so that nobody else can tell whose it is or
// ask for it; and the key that seals what is in it.

import (
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"

	"golang.org/x/crypto/chacha20poly1305"
	"google.golang.org/protobuf/proto"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/objects"
	pb "github.com/echofog/echofog-core/internal/v2/objects/pb"
	"github.com/echofog/echofog-core/internal/v2/secret"
)

var errOwnRecord = errors.New("identity: not a record of this account")

func (a *Account) ownSecret(info string) (out []byte, err error) {
	err = a.seed.Use(func(seed []byte) error {
		out, err = hkdf.Key(sha256.New, seed, nil, info, 32)
		return err
	})
	return out, err
}

func (a *Account) ownRecordSigner(device keys.AKey) (*keys.Signer, error) {
	seed, err := a.ownSecret(objects.LabelOwnDevices + " sign\x00" + string(device))
	if err != nil {
		return nil, err
	}
	defer secret.Wipe(seed)
	return keys.NewEd25519Signer(seed)
}

// OwnRecordID is the signer under which the record of the device is looked for.
func (a *Account) OwnRecordID(device keys.AKey) ([32]byte, error) {
	s, err := a.ownRecordSigner(device)
	if err != nil {
		return [32]byte{}, err
	}
	return s.Public().ID(), nil
}

// SealOwnRecord makes the record that holds card, the card of device.
func (a *Account) SealOwnRecord(device keys.AKey, card []byte, seq, notAfter uint64) ([]byte, error) {
	signer, err := a.ownRecordSigner(device)
	if err != nil {
		return nil, err
	}
	key, err := a.ownSecret(objects.LabelOwnDevices + " seal")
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
	body, err := objects.Marshal(&pb.OwnRecord{Sealed: aead.Seal(nonce, nonce, card, device)})
	if err != nil {
		return nil, err
	}
	return objects.Seal(objects.LabelOwnDevices, signer, seq, notAfter, body)
}

// OpenOwnRecord is the card a record of device holds.
func (a *Account) OpenOwnRecord(device keys.AKey, env *objects.Envelope) ([]byte, error) {
	id, err := a.OwnRecordID(device)
	if err != nil {
		return nil, err
	}
	var body pb.OwnRecord
	if env.Label != objects.LabelOwnDevices || env.SignerID() != id || proto.Unmarshal(env.Body, &body) != nil {
		return nil, errOwnRecord
	}
	key, err := a.ownSecret(objects.LabelOwnDevices + " seal")
	if err != nil {
		return nil, err
	}
	defer secret.Wipe(key)
	aead, err := chacha20poly1305.NewX(key)
	if err != nil {
		return nil, err
	}
	sealed := body.GetSealed()
	if len(sealed) < aead.NonceSize() {
		return nil, errOwnRecord
	}
	card, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], device)
	if err != nil {
		return nil, errOwnRecord
	}
	return card, nil
}
