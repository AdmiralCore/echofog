package mobile

import "errors"

// HasAccount reports whether the data directory holds a sealed account.
func HasAccount(dataDir string) (bool, error) { return false, errors.New("mobile: not written yet") }

// CheckPhrase says what is wrong with a typed recovery phrase.
func CheckPhrase(phrase string) string { return "not written yet" }

// CreateAccount seals the phrase as the account of a clean install.
func CreateAccount(dataDir, phrase string, ss SecretStore) error {
	return errors.New("mobile: not written yet")
}
