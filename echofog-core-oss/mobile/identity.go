package mobile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/tyler-smith/go-bip39"

	"github.com/echofog/echofog-core/internal/v2/identity"
)

const (
	deviceNS     = "v2/device"
	deviceKey    = "keys"
	deviceSeqKey = "listseq"
	identityFile = "identity.sealed"
	// identityEntropy is mixed into the keystore wrap, so the blob opens for this purpose only.
	identityEntropy = "echofog/mobile/identity/v1"
	// linkedFile holds the root of the key tree of a profile that was linked to an account on another device (MULTIDEVICE-2B-2): sealed
	// as the phrase is, but this profile has no phrase. linkedEntropy keeps its blob from opening as a phrase.
	linkedFile    = "identity.root.sealed"
	linkedEntropy = "echofog/mobile/identity/linked-root/v1"
)

// NewMnemonic returns a new recovery phrase of 12 words. The app shows it to the user and may pass
// it back in the configuration (mnemonic).
func NewMnemonic() (string, error) { return identity.NewMnemonic(12) }

// protector adapts the app's SecretStore to identity.Protector (node.Profile.SecretStore).
type protector struct{ s SecretStore }

func (p protector) Protect(secret, entropy []byte) ([]byte, error) { return p.s.Wrap(secret, entropy) }
func (p protector) Unprotect(blob, entropy []byte) ([]byte, error) { return p.s.Unwrap(blob, entropy) }

// loadAccount returns the account of the node. The phrase comes, in order, from the configuration
// (the app owns it), from a throwaway one (ephemeral), or from the file the keystore sealed. When
// nothing is sealed yet a new phrase is made and sealed; without a keystore that would keep nothing,
// so it fails closed (platforms.md §2 secret_store).
func loadAccount(cfg config, ss SecretStore) (*identity.Account, error) {
	phrase := cfg.Mnemonic
	switch {
	case phrase != "":
	case cfg.Ephemeral:
		p, err := identity.NewMnemonic(12)
		if err != nil {
			return nil, err
		}
		phrase = p
	case ss == nil:
		return nil, errors.New("mobile: no recovery phrase and no secret store: the account would not be kept")
	case LinkedProfile(cfg.DataDir):
		root, err := openLinkedRoot(cfg.DataDir, ss)
		if err != nil {
			return nil, err
		}
		defer func() {
			for i := range root {
				root[i] = 0
			}
		}()
		acc, err := identity.FromMaster(root[:32], root[32:], identity.DefaultAccount)
		if err != nil {
			return nil, fmt.Errorf("mobile: identity: %w", err)
		}
		return acc, nil
	default:
		p, err := sealedPhrase(cfg.DataDir, ss)
		if err != nil {
			return nil, err
		}
		phrase = p
	}
	// a phone is a client profile: the same phrase gives the same account as on a computer
	acc, err := identity.FromClientMnemonic(phrase, "")
	if err != nil {
		return nil, fmt.Errorf("mobile: identity: %w", err)
	}
	return acc, nil
}

// sealedPhrase reads the phrase sealed by the keystore, or makes one and seals it.
func sealedPhrase(dir string, ss SecretStore) (string, error) {
	if LinkedProfile(dir) {
		return "", ErrPhraseOnMainDevice // a new phrase is never made for a linked profile: it would be another account
	}
	path := filepath.Join(dir, identityFile)
	blob, err := os.ReadFile(path)
	if err == nil {
		raw, err := ss.Unwrap(blob, []byte(identityEntropy))
		if err != nil {
			return "", fmt.Errorf("mobile: the keystore did not open the account: %w", err)
		}
		phrase := string(raw)
		for i := range raw {
			raw[i] = 0
		}
		return phrase, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("mobile: account file: %w", err)
	}
	phrase, err := identity.NewMnemonic(12)
	if err != nil {
		return "", err
	}
	if err := sealPhrase(dir, phrase, ss); err != nil {
		return "", err
	}
	return phrase, nil
}

// sealPhrase writes the phrase sealed by the keystore as the account file of dir.
func sealPhrase(dir, phrase string, ss SecretStore) error {
	raw := []byte(phrase)
	blob, err := ss.Wrap(raw, []byte(identityEntropy))
	for i := range raw {
		raw[i] = 0
	}
	if err != nil {
		return fmt.Errorf("mobile: the keystore did not seal the account: %w", err)
	}
	return writeAccountFile(dir, blob)
}

// linkRoot is the root of the account's key tree (the 64-byte BIP-39 seed of the phrase, as identity.FromClientMnemonic takes
// it) for a device being linked. The caller wipes it.
func linkRoot(dir string, ss SecretStore) ([]byte, error) {
	if LinkedProfile(dir) {
		return openLinkedRoot(dir, ss)
	}
	phrase, err := sealedPhrase(dir, ss)
	if err != nil {
		return nil, err
	}
	return bip39.NewSeed(phrase, ""), nil
}
