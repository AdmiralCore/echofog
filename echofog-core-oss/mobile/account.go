package mobile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tyler-smith/go-bip39"

	"github.com/echofog/echofog-core/internal/v2/node"
	"github.com/echofog/echofog-core/internal/v2/store"
)

// What the host's own screens need to make the account of a clean install: a new phrase
// (NewMnemonic) shown and confirmed, or one typed there. These are exported functions for native
// code. They are no commands and are on no allow list, so a phrase never passes the web page, and
// nothing here gives a sealed phrase back.

// HasAccount reports whether the data directory holds a sealed account. An error means that it
// cannot be told: the host must not make an account then.
func HasAccount(dataDir string) (bool, error) {
	if strings.TrimSpace(dataDir) == "" {
		return false, errors.New("mobile: data_dir is required")
	}
	for _, name := range []string{identityFile, linkedFile} {
		_, err := os.Stat(filepath.Join(dataDir, name))
		switch {
		case err == nil:
			return true, nil
		case errors.Is(err, os.ErrNotExist):
		default:
			return false, fmt.Errorf("mobile: account file: %w", err)
		}
	}
	return false, nil
}

// normalPhrase returns the phrase as typed in its canonical form, or what is wrong with it: "count:N"
// (N words, not 12 or 24), "word:I" (the I-th word is not in the list) or "checksum".
func normalPhrase(typed string) (phrase, problem string) {
	words := strings.Fields(strings.ToLower(typed))
	if n := len(words); n != 12 && n != 24 {
		return "", "count:" + strconv.Itoa(n)
	}
	for i, w := range words {
		if _, ok := bip39.GetWordIndex(w); !ok {
			return "", "word:" + strconv.Itoa(i+1)
		}
	}
	phrase = strings.Join(words, " ")
	if !bip39.IsMnemonicValid(phrase) {
		return "", "checksum"
	}
	return phrase, ""
}

// CheckPhrase says what is wrong with a typed recovery phrase, as a code the host has its own words
// for (normalPhrase); "" when nothing is. A typo caught here does not become another account.
func CheckPhrase(phrase string) string {
	_, problem := normalPhrase(phrase)
	return problem
}

// CreateAccount seals the phrase as the account of the data directory, for the next Start. It makes
// an account only where there is none and only while no node runs: an account is never replaced. A
// phrase with an extra BIP-39 passphrase is not supported; it would give another account.
func CreateAccount(dataDir, phrase string, ss SecretStore) error {
	return createAccount(dataDir, phrase, ss, false)
}

// RestoreAccount is CreateAccount for a phrase of an account that already lives, typed by the person: the profile signs
// no device list until the account's list reaches it or it takes the account over (objects.md §6).
func RestoreAccount(dataDir, phrase string, ss SecretStore) error {
	return createAccount(dataDir, phrase, ss, true)
}

// restoredFile marks, in the data directory, an account made from a typed phrase.
const restoredFile = "restored.v2"

func createAccount(dataDir, phrase string, ss SecretStore, restored bool) error {
	lockIdle()
	defer mu.Unlock() // no Start comes in between
	if cur != nil {
		return errors.New("mobile: a node runs")
	}
	norm, problem := normalPhrase(phrase)
	if problem != "" {
		return errors.New("mobile: the phrase is not valid: " + problem)
	}
	if ss == nil {
		return errors.New("mobile: no secret store: the account would not be kept")
	}
	has, err := HasAccount(dataDir)
	if err != nil {
		return err
	}
	if has {
		return errors.New("mobile: there is an account already")
	}
	mark := filepath.Join(dataDir, restoredFile)
	if !restored {
		if err := os.Remove(mark); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("mobile: account file: %w", err)
		}
	} else if err := writeSealedFile(dataDir, restoredFile, []byte{1}); err != nil {
		return err
	}
	return sealPhrase(dataDir, norm, ss)
}

// applyRestored puts the mark of a restored account into the store of the profile.
func applyRestored(dataDir string, st *store.Store) error {
	_, err := os.Stat(filepath.Join(dataDir, restoredFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return st.Store(node.PublishNamespace).Put([]byte(node.RestoredKey), []byte{1})
}

// ErrPhraseOnMainDevice is the answer to a request for the phrase of a linked profile: it holds the key tree, not the phrase.
var ErrPhraseOnMainDevice = errors.New("mobile: the phrase is kept on the main device")

// LinkedProfile reports whether the account of the data directory was made by linking this device to an account of another
// one: it has no phrase, and the host says "the phrase is kept on the main device" where it would show it.
func LinkedProfile(dataDir string) bool {
	_, err := os.Stat(filepath.Join(dataDir, linkedFile))
	return err == nil
}

// CreateLinkedAccount seals the root of a key tree (64 bytes) as the account of the data directory, for the next Start. It
// makes an account only where there is none and only while no node runs, as CreateAccount does. root is wiped, also when
// the call fails.
func CreateLinkedAccount(dataDir string, root []byte, ss SecretStore) error {
	defer func() {
		for i := range root {
			root[i] = 0
		}
	}()
	lockIdle()
	defer mu.Unlock()
	if cur != nil {
		return errors.New("mobile: a node runs")
	}
	if len(root) != 64 {
		return errors.New("mobile: the root of a key tree is 64 bytes")
	}
	if ss == nil {
		return errors.New("mobile: no secret store: the account would not be kept")
	}
	has, err := HasAccount(dataDir)
	if err != nil {
		return err
	}
	if has {
		return errors.New("mobile: there is an account already")
	}
	blob, err := ss.Wrap(root, []byte(linkedEntropy))
	if err != nil {
		return fmt.Errorf("mobile: the keystore did not seal the account: %w", err)
	}
	return writeSealedFile(dataDir, linkedFile, blob)
}

// openLinkedRoot reads the root of a linked profile; the caller wipes it.
func openLinkedRoot(dir string, ss SecretStore) ([]byte, error) {
	blob, err := os.ReadFile(filepath.Join(dir, linkedFile))
	if err != nil {
		return nil, fmt.Errorf("mobile: account file: %w", err)
	}
	root, err := ss.Unwrap(blob, []byte(linkedEntropy))
	if err != nil {
		return nil, fmt.Errorf("mobile: the keystore did not open the account: %w", err)
	}
	if len(root) != 64 {
		return nil, errors.New("mobile: the sealed root is damaged")
	}
	return root, nil
}
