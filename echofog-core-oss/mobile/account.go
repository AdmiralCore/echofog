package mobile

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/tyler-smith/go-bip39"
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
	_, err := os.Stat(filepath.Join(dataDir, identityFile))
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, os.ErrNotExist):
		return false, nil
	}
	return false, fmt.Errorf("mobile: account file: %w", err)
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
	return sealPhrase(dataDir, norm, ss)
}
