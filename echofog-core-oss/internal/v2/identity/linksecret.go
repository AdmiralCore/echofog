package identity

import (
	"errors"

	"github.com/echofog/echofog-core/internal/v2/keys"
	"github.com/echofog/echofog-core/internal/v2/secret"
)

// ErrLinkSecret reports bytes that are not the secret of an account.
var ErrLinkSecret = errors.New("identity: not the secret of an account")

const linkSecretLen = 4 + 32 + 32

// LinkSecret is what a second device needs to become this account (LINK, variant A: one account key on every device): the
// index, the seed of the account key and the storage key. It is sealed to the new device and goes nowhere else; the caller wipes it.
func (a *Account) LinkSecret() ([]byte, error) {
	out := make([]byte, 0, linkSecretLen)
	out = append(out, byte(a.index>>24), byte(a.index>>16), byte(a.index>>8), byte(a.index))
	if err := a.seed.Use(func(b []byte) error { out = append(out, b...); return nil }); err != nil {
		return nil, err
	}
	if err := a.storageKey.Use(func(b []byte) error { out = append(out, b...); return nil }); err != nil {
		secret.Wipe(out)
		return nil, err
	}
	return out, nil
}

// AccountFromLinkSecret rebuilds the account a LinkSecret came from.
func AccountFromLinkSecret(b []byte) (*Account, error) {
	if len(b) != linkSecretLen {
		return nil, ErrLinkSecret
	}
	index := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	signer, err := keys.NewEd25519Signer(b[4:36])
	if err != nil {
		return nil, ErrLinkSecret
	}
	pub := signer.Public()
	return &Account{
		index:      index,
		seed:       secret.New(append([]byte(nil), b[4:36]...)),
		storageKey: secret.New(append([]byte(nil), b[36:]...)),
		pub:        append(keys.AKey(nil), pub...),
		nodeID:     pub.ID(),
	}, nil
}
