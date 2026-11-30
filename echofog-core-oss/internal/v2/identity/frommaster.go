package identity

import (
	"errors"

	"github.com/tyler-smith/go-bip39"

	"github.com/echofog/echofog-core/internal/v2/secret"
)

// ErrMaster reports a root key or chain code that is not 32 bytes.
var ErrMaster = errors.New("identity: bad master key")

// FromMaster restores the account from the root of a key tree: the key and the chain code the path
// m/44'/999'/index'/0' starts at. A desktop or CLI node profile keeps exactly that pair, never the
// phrase, and AD7 requires the same account key as v1: the derivation from here on is the one
// FromMnemonicIndex runs. The caller keeps its slices; FromMaster copies them.
func FromMaster(key, chain []byte, index uint32) (*Account, error) {
	if len(key) != 32 || len(chain) != 32 {
		return nil, ErrMaster
	}
	return accountFromMasterOwned(append([]byte(nil), key...), append([]byte(nil), chain...), index)
}

// FromClientMnemonic restores the account of a client profile (desktop, CLI node, phone) from its
// recovery phrase and optional BIP-39 passphrase. The root is the 64-byte BIP-39 seed itself, key
// and chain code, with no SLIP-0010 master step (README.md §5.1): the root the desktop stores, as
// keymanager.KeyManagerFromPhrase makes it. FromMnemonic is the derivation of a server profile and
// gives another account for the same phrase.
func FromClientMnemonic(phrase, passphrase string) (*Account, error) {
	norm, err := normalizePhrase(phrase)
	if err != nil {
		return nil, err
	}
	seed := bip39.NewSeed(norm, passphrase)
	defer secret.Wipe(seed)
	return FromMaster(seed[:32], seed[32:], DefaultAccount)
}
