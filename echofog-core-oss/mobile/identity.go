package mobile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/echofog/echofog-core/internal/v2/identity"
	"github.com/echofog/echofog-core/internal/v2/store"
)

const (
	deviceNS     = "v2/device"
	deviceKey    = "keys"
	deviceSeqKey = "listseq"
	identityFile = "identity.sealed"
	// identityEntropy is mixed into the keystore wrap, so the blob opens for this purpose only.
	identityEntropy = "echofog/mobile/identity/v1"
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
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(dir, identityFile)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, blob, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// deviceKeys loads the device secrets from the sealed store, or makes and keeps them: they are
// random, never derived from the account (K1), and a new install is a new device. An ephemeral
// node keeps nothing.
func deviceKeys(kv store.KV, ephemeral bool) (*identity.Device, error) {
	if ephemeral {
		return identity.NewDevice()
	}
	raw, err := kv.Get([]byte(deviceKey))
	if err == nil && len(raw) == 96 {
		return identity.DeviceFromKeys(raw[:32], raw[32:64], raw[64:])
	}
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return nil, err
	}
	dev, err := identity.NewDevice()
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 0, 96)
	err = dev.WithSeed(func(b []byte) error { buf = append(buf, b...); return nil })
	if err == nil {
		err = dev.Handshake().WithPrivate(func(b []byte) error { buf = append(buf, b...); return nil })
	}
	if err == nil {
		err = dev.Masking().WithPrivate(func(b []byte) error { buf = append(buf, b...); return nil })
	}
	if err == nil && len(buf) == 96 {
		err = kv.Put([]byte(deviceKey), buf)
	}
	for i := range buf {
		buf[i] = 0
	}
	if err != nil {
		dev.Destroy()
		return nil, err
	}
	return dev, nil
}

// nextDeviceListSeq returns the sequence of the device list to be sealed at now and keeps it.
func nextDeviceListSeq(kv store.KV, now time.Time) (uint64, error) {
	var last uint64
	if raw, err := kv.Get([]byte(deviceSeqKey)); err == nil {
		last, _ = strconv.ParseUint(string(raw), 10, 64)
	}
	seq := identity.NextDeviceListSeq(last, now)
	return seq, kv.Put([]byte(deviceSeqKey), []byte(strconv.FormatUint(seq, 10)))
}
